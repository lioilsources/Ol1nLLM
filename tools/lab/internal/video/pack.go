package video

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"time"

	xdraw "golang.org/x/image/draw"
)

// PackFormat names the file the app's beat player imports.
const PackFormat = "ol1n-beatpack"

// PackManifest is manifest.json inside a .beatpack (a zip of JPEG slides).
// The app plays slides on beats it hears through the microphone: a slide
// lasts Beats beats of the live tempo, so the cuts land where the render
// put them on the track's kick (time.sync).
type PackManifest struct {
	Format  string      `json:"format"`
	Version int         `json:"version"`
	Name    string      `json:"name"`
	Width   int         `json:"width"`
	Height  int         `json:"height"`
	BPM     float64     `json:"bpm,omitempty"` // tempo of the track the plan was synced to (0 = none)
	Parts   []PackPart  `json:"parts"`
	Slides  []PackSlide `json:"slides"`
	Created string      `json:"created"`
}

// PackPart is one video of the storyboard: slides [From, To) of the pack.
type PackPart struct {
	Name string `json:"name"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

// PackSlide is one picture and how long it holds, in beats.
type PackSlide struct {
	File  string  `json:"file"`
	Beats float64 `json:"beats"`
	Fade  float64 `json:"fade,omitempty"` // share of the slide spent crossfading into the next
	Title string  `json:"title,omitempty"`
}

// PackOptions: what to pack and how large the pictures are.
type PackOptions struct {
	LabDir   string
	Out      string   // the .beatpack file
	Only     []string // part names (empty = all)
	Thumbs   bool
	Width    int // output width in px (0 = the layout's); height keeps the aspect
	Quality  int // JPEG quality (0 = 82)
	Progress func(done, total int)
}

// PackBeats is how many beats each slide of a part lasts. With time.sync the
// slide times sit on the beat grid of a track of `bpm`, so the length is a
// whole number of quarter beats; without sync every slide is one beat.
func PackBeats(v VideoPart, bpm float64) []float64 {
	n := v.To - v.From
	out := make([]float64, n)
	for k := range out {
		out[k] = 1
		if bpm > 0 && len(v.Times) == n+1 {
			b := (v.Times[k+1] - v.Times[k]) * bpm / 60
			out[k] = math.Max(0.25, math.Round(b*4)/4)
		}
	}
	return out
}

// Pack writes the selected parts of a storyboard as one .beatpack: the same
// frames the render draws, as JPEG, plus a manifest with beats per slide.
func Pack(ctx context.Context, sb *Storyboard, opt PackOptions) (*PackManifest, error) {
	if sb.Layout == nil {
		return nil, fmt.Errorf("scénář nemá rozložení")
	}
	only := map[string]bool{}
	for _, n := range opt.Only {
		only[n] = true
	}
	bpm := 0.0
	if sb.Sync != nil {
		bpm = sb.Sync.BPM
	}
	l := sb.Layout
	w, h := l.W, l.H
	if opt.Width > 0 && opt.Width < l.W {
		w, h = opt.Width, int(math.Round(float64(l.H)*float64(opt.Width)/float64(l.W)))
	}
	q := opt.Quality
	if q <= 0 {
		q = 82
	}
	man := &PackManifest{Format: PackFormat, Version: 1, Name: sb.Recipe.Name, Width: w, Height: h,
		BPM: math.Round(bpm*100) / 100, Created: time.Now().Format(time.RFC3339)}
	var src []int // storyboard slide index per pack slide
	for _, v := range sb.Videos {
		if len(only) > 0 && !only[v.Name] {
			continue
		}
		beats := PackBeats(v, bpm)
		part := PackPart{Name: v.Name, From: len(src)}
		for k := 0; k < v.To-v.From; k++ {
			s := PackSlide{File: fmt.Sprintf("slides/%05d.jpg", len(src)+1), Beats: beats[k],
				Title: sb.Slides[v.From+k].Title}
			switch {
			case len(v.Fades) == v.To-v.From:
				s.Fade = v.Fades[k]
			case sb.Recipe.Time.Fade != nil:
				s.Fade = *sb.Recipe.Time.Fade
			}
			man.Slides = append(man.Slides, s)
			src = append(src, v.From+k)
		}
		part.To = len(src)
		man.Parts = append(man.Parts, part)
	}
	if len(src) == 0 {
		return nil, fmt.Errorf("žádný díl ke zabalení (--only %v)", opt.Only)
	}

	if err := os.MkdirAll(filepath.Dir(opt.Out), 0o755); err != nil {
		return nil, err
	}
	tmp := opt.Out + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	zw := zip.NewWriter(f)
	mj, err := json.MarshalIndent(man, "", " ")
	if err != nil {
		return nil, err
	}
	mw, err := zw.Create("manifest.json")
	if err != nil {
		return nil, err
	}
	if _, err := mw.Write(mj); err != nil {
		return nil, err
	}

	// Slides are composed and encoded by a pool, written in order. JPEG is
	// already compressed, so entries are stored.
	comp := &Composer{LabDir: opt.LabDir, SB: sb, Thumbs: opt.Thumbs}
	type encoded struct {
		data []byte
		err  error
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	slots := make([]chan encoded, len(src))
	for i := range slots {
		slots[i] = make(chan encoded, 1)
	}
	jobs := make(chan int)
	go func() {
		defer close(jobs)
		for i := range src {
			select {
			case jobs <- i:
			case <-cctx.Done():
				return
			}
		}
	}()
	workers := max(2, runtime.NumCPU()-1)
	sem := make(chan struct{}, 2*workers) // bounds encoded slides waiting in memory
	for range workers {
		go func() {
			for i := range jobs {
				select {
				case sem <- struct{}{}:
				case <-cctx.Done():
					return
				}
				img, err := comp.Compose(src[i])
				if err != nil {
					slots[i] <- encoded{err: err}
					continue
				}
				var out image.Image = img
				if w != l.W {
					small := image.NewRGBA(image.Rect(0, 0, w, h))
					xdraw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), xdraw.Src, nil)
					out = small
				}
				var buf bytes.Buffer
				err = jpeg.Encode(&buf, out, &jpeg.Options{Quality: q})
				slots[i] <- encoded{data: buf.Bytes(), err: err}
			}
		}()
	}
	for i := range src {
		var e encoded
		select {
		case e = <-slots[i]:
		case <-ctx.Done():
			return nil, fmt.Errorf("zrušeno")
		}
		<-sem
		if e.err != nil {
			return nil, fmt.Errorf("snímek %d: %w", i+1, e.err)
		}
		ew, err := zw.CreateHeader(&zip.FileHeader{Name: man.Slides[i].File, Method: zip.Store})
		if err != nil {
			return nil, err
		}
		if _, err := ew.Write(e.data); err != nil {
			return nil, err
		}
		if opt.Progress != nil {
			opt.Progress(i+1, len(src))
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, opt.Out); err != nil {
		return nil, err
	}
	ok = true
	return man, nil
}
