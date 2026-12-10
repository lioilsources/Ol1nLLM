package video

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const runGrid = "20260201-000001"

// gridStyles: baseline first, then s1…s6 in picker order.
var gridStyles = []string{Baseline, "s1", "s2", "s3", "s4", "s5", "s6"}

// gridFixture: one run, models m0 m1 m2 × the seven grid styles, one prompt.
func gridFixture(t *testing.T) string {
	t.Helper()
	lab := t.TempDir()
	var metas []StyleMeta
	for _, s := range gridStyles[1:] {
		metas = append(metas, StyleMeta{ID: s, Label: strings.ToUpper(s), Kind: "medium"})
	}
	var cells []fakeCell
	for _, m := range []string{"m0", "m1", "m2"} {
		for _, s := range gridStyles {
			st := s
			if st == Baseline {
				st = ""
			}
			cells = append(cells, fakeCell{model: m, style: st, scene: "s", seed: 1})
		}
	}
	writeRun(t, lab, fakeRun{id: runGrid, styles: metas, cells: cells})
	return lab
}

func planGrid(t *testing.T, extra string) *Storyboard {
	t.Helper()
	col := mustLoad(t, gridFixture(t))
	return mustPlan(t, col, "name: g\nsource: {runs: ["+runGrid+"]}\n"+extra)
}

// cells lists a slide's tiles as model/style ("-" for none).
func cells(s Slide) []string {
	var out []string
	for _, t := range s.Tiles {
		if t == nil {
			out = append(out, "-")
			continue
		}
		st := t.Style
		if st == Baseline {
			st = "b"
		}
		out = append(out, t.Model+"/"+st)
	}
	return out
}

func TestGridStripPagesStylesPerModel(t *testing.T) {
	sb := planGrid(t, "frame: {tiles: style, page: 1x3, title: model}\ntime: {axes: [model]}\n")
	// 3 models × ceil(7/3) pages.
	if len(sb.Slides) != 9 {
		t.Fatalf("snímků %d, čekám 9", len(sb.Slides))
	}
	if got := cells(sb.Slides[0]); !reflect.DeepEqual(got, []string{"m0/b", "m0/s1", "m0/s2"}) {
		t.Fatalf("první stránka %v", got)
	}
	// The last page wraps round to the first styles.
	if got := cells(sb.Slides[2]); !reflect.DeepEqual(got, []string{"m0/s6", "m0/b", "m0/s1"}) {
		t.Fatalf("poslední stránka %v", got)
	}
	if sb.Slides[3].Title != "M m1" {
		t.Fatalf("titulek je model pásu: %q", sb.Slides[3].Title)
	}
	l := sb.Layout
	if !l.Page || l.Rows != 1 || l.Cols != 3 || len(l.Tiles) != 3 || l.Motion != "" {
		t.Fatalf("rozložení %+v", l)
	}
}

func TestGridSinglePageDoesNotWrap(t *testing.T) {
	sb := planGrid(t, "select: {model: m1, style: [s1, s2]}\nframe: {tiles: style, page: 1x4}\n")
	if len(sb.Slides) != 1 {
		t.Fatalf("snímků %d", len(sb.Slides))
	}
	if got := cells(sb.Slides[0]); !reflect.DeepEqual(got, []string{"m1/s1", "m1/s2", "-", "-"}) {
		t.Fatalf("jedna stránka se neopakuje: %v", got)
	}
}

func TestGridMatrixModelRowsStyleColumns(t *testing.T) {
	sb := planGrid(t, "frame: {tiles: style, rows: model, page: 2x3, captions: auto}\n")
	// Model blocks outside (ceil(3/2)), style pages inside (ceil(7/3)).
	if len(sb.Slides) != 6 {
		t.Fatalf("snímků %d, čekám 6", len(sb.Slides))
	}
	if got := cells(sb.Slides[0]); !reflect.DeepEqual(got, []string{"m0/b", "m0/s1", "m0/s2", "m1/b", "m1/s1", "m1/s2"}) {
		t.Fatalf("první stránka %v", got)
	}
	if got := cells(sb.Slides[1]); !reflect.DeepEqual(got, []string{"m0/s3", "m0/s4", "m0/s5", "m1/s3", "m1/s4", "m1/s5"}) {
		t.Fatalf("druhá stránka stylů %v", got)
	}
	// Second block: m2 and m0 again (the model axis has two blocks).
	if got := cells(sb.Slides[3]); !reflect.DeepEqual(got, []string{"m2/b", "m2/s1", "m2/s2", "m0/b", "m0/s1", "m0/s2"}) {
		t.Fatalf("druhý blok modelů %v", got)
	}
	if c := sb.Slides[0].Captions[4]; !reflect.DeepEqual(c, []string{"M m1", "S1 (y)"}) {
		t.Fatalf("popisek auto = řádek, sloupec: %v", c)
	}
	l := sb.Layout
	if l.Rows != 2 || l.Cols != 3 || len(l.Tiles) != 6 || l.Grid == nil {
		t.Fatalf("rozložení %+v", l)
	}
	// Inside the safe band, cells StepX / StepY apart.
	if l.Grid.Y < int(0.085*float64(l.H)) || l.Grid.Y+l.Grid.H > int(0.88*float64(l.H))+1 {
		t.Fatalf("mřížka mimo bezpečnou zónu: %+v", l.Grid)
	}
	if l.Tiles[1].Pic.X-l.Tiles[0].Pic.X != l.StepX || l.Tiles[3].Pic.Y-l.Tiles[0].Pic.Y != l.StepY {
		t.Fatalf("krok mřížky %+v", l)
	}
}

func TestGridRowsAxisIsARole(t *testing.T) {
	// model has a role in frame.rows: no missing role, no time axis needed.
	sb := planGrid(t, "frame: {tiles: style, rows: model, page: 3x7}\n")
	if len(sb.Recipe.Time.Axes) != 0 || len(sb.Slides) != 1 {
		t.Fatalf("osy času %v, snímků %d", sb.Recipe.Time.Axes, len(sb.Slides))
	}
	_, err := ParseRecipes([]byte("source: {runs: [a]}\nframe: {tiles: style, rows: model, page: 2x2}\ntime: {axes: [model]}\n"))
	if err == nil || !strings.Contains(err.Error(), "jednu roli") {
		t.Fatalf("model v rows i v čase: %v", err)
	}
}

func TestGridScrollRowsIsASeamlessLoop(t *testing.T) {
	sb := planGrid(t, "frame: {tiles: style, rows: model, page: 2x3, motion: rows}\ntime: {fade: 0}\n")
	// Two lane blocks × one slide per tile step of the 7-style loop.
	if len(sb.Slides) != 14 {
		t.Fatalf("snímků %d, čekám 14", len(sb.Slides))
	}
	l := sb.Layout
	if len(l.Tiles) != 2*4 || l.TileCols() != 4 || l.ExtW != l.W+l.StepX || l.ExtH != l.H {
		t.Fatalf("rozložení: %d dlaždic, plátno %dx%d", len(l.Tiles), l.ExtW, l.ExtH)
	}
	row := func(s Slide, r int) []string { return cells(s)[r*4 : r*4+4] }
	for i := 0; i < 6; i++ {
		a, b := sb.Slides[i], sb.Slides[i+1]
		// Even row moves left: the next slide starts one tile further.
		if !reflect.DeepEqual(row(a, 0)[1:], row(b, 0)[:3]) {
			t.Fatalf("řada 0, snímek %d→%d: %v → %v", i, i+1, row(a, 0), row(b, 0))
		}
		// Odd row moves right.
		if !reflect.DeepEqual(row(a, 1)[:3], row(b, 1)[1:]) {
			t.Fatalf("řada 1, snímek %d→%d: %v → %v", i, i+1, row(a, 1), row(b, 1))
		}
	}
	// After the whole loop the lanes are back where they started.
	if !reflect.DeepEqual(row(sb.Slides[6], 0)[1:], row(sb.Slides[0], 0)[:3]) {
		t.Fatal("smyčka nenavazuje")
	}
	if row(sb.Slides[0], 0)[0] != "m0/b" || row(sb.Slides[0], 1)[1] != "m1/b" {
		t.Fatalf("start: %v", cells(sb.Slides[0]))
	}
}

func TestGridScrollColsLanesAreColumns(t *testing.T) {
	sb := planGrid(t, "frame: {tiles: style, rows: model, page: 2x3, motion: cols}\n")
	// ceil(7/3) column blocks × a slide per model step.
	if len(sb.Slides) != 9 {
		t.Fatalf("snímků %d, čekám 9", len(sb.Slides))
	}
	l := sb.Layout
	if len(l.Tiles) != 3*3 || l.ExtH != l.H+l.StepY || l.ExtW != l.W {
		t.Fatalf("rozložení %+v", l)
	}
	col := func(s Slide, c int) []string {
		all := cells(s)
		return []string{all[c], all[3+c], all[6+c]}
	}
	a, b := sb.Slides[0], sb.Slides[1]
	if !reflect.DeepEqual(col(a, 0)[1:], col(b, 0)[:2]) || !reflect.DeepEqual(col(a, 1)[:2], col(b, 1)[1:]) {
		t.Fatalf("sloupce: %v → %v", cells(a), cells(b))
	}
	if col(a, 0)[0] != "m0/b" || col(a, 2)[0] != "m0/s2" {
		t.Fatalf("sloupec = styl: %v", cells(a))
	}
}

func TestWaveOrder(t *testing.T) {
	near := func(got []float64, want ...float64) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if d := got[i] - want[i]; d > 1e-9 || d < -1e-9 {
				return false
			}
		}
		return true
	}
	if w := WaveOrder(2, 3, MotionZigzag); !near(w, 0, .2, .4, 1, .8, .6) {
		t.Fatalf("zigzag %v", w)
	}
	if w := WaveOrder(2, 2, MotionDiagonal); !near(w, 0, 1.0/3, 2.0/3, 1) {
		t.Fatalf("diagonal %v", w)
	}
	in := WaveOrder(3, 3, MotionSnakeIn)
	if in[0] != 0 || in[4] != 1 || in[3] != 7.0/8 {
		t.Fatalf("snake-in: spirála zvenku dovnitř %v", in)
	}
	out := WaveOrder(3, 3, MotionSnakeOut)
	if out[4] != 0 || out[0] != 1 {
		t.Fatalf("snake-out: obráceně %v", out)
	}
}

// paint fills each tile box of a canvas with a byte naming its picture.
func paint(l *Layout, s Slide, ids map[string]byte) []byte {
	w, h := l.Canvas()
	buf := make([]byte, w*h)
	for k, b := range l.Tiles {
		if k >= len(s.Tiles) || s.Tiles[k] == nil {
			continue
		}
		key := s.Tiles[k].Model + s.Tiles[k].Style
		if _, ok := ids[key]; !ok {
			ids[key] = byte(len(ids) + 100) // above the background byte
		}
		for y := b.Pic.Y; y < b.Pic.Y+b.Pic.H; y++ {
			for x := b.Pic.X; x < b.Pic.X+b.Pic.W; x++ {
				buf[y*w+x] = ids[key]
			}
		}
	}
	return buf
}

func TestScrollFrameJoinsSlides(t *testing.T) {
	for _, m := range []string{MotionRows, MotionCols} {
		sb := planGrid(t, fmt.Sprintf("frame: {tiles: style, rows: model, page: 2x3, motion: %s}\noutput: {size: 270x480}\n", m))
		l := sb.Layout
		ids := map[string]byte{}
		end := make([]byte, l.W*l.H)
		start := make([]byte, l.W*l.H)
		for i := 0; i+1 < 3; i++ {
			ScrollFrame(end, paint(l, sb.Slides[i], ids), 1, l, 1)
			ScrollFrame(start, paint(l, sb.Slides[i+1], ids), 1, l, 0)
			if !reflect.DeepEqual(end, start) {
				t.Fatalf("%s: konec snímku %d se liší od začátku dalšího", m, i)
			}
		}
		// Nothing of the extra lane shows outside the grid.
		g := l.Grid
		for y := 0; y < l.H; y++ {
			for x := 0; x < l.W; x++ {
				in := x >= g.X && x < g.X+g.W && y >= g.Y && y < g.Y+g.H
				if !in && start[y*l.W+x] >= 100 {
					t.Fatalf("%s: dlaždice mimo mřížku na %d,%d", m, x, y)
				}
			}
		}
	}
}

func TestWaveFrameFlipsReachedCells(t *testing.T) {
	sb := planGrid(t, "frame: {tiles: style, rows: model, page: 2x3, motion: zigzag}\ntime: {rate: 0.5, fade: 0.8}\noutput: {size: 270x480}\n")
	l := sb.Layout
	if len(l.Wave) != 6 {
		t.Fatalf("vlna %v", l.Wave)
	}
	cur := make([]byte, l.W*l.H)
	next := make([]byte, l.W*l.H)
	for i := range next {
		next[i] = 1
	}
	WaveFrame(cur, next, 1, l, 0.5) // zigzag 2×3: cells 0, 1, 2 (ranks 0, .2, .4) flipped
	at := func(k int) byte { p := l.Tiles[k].Pic; return cur[(p.Y+p.H/2)*l.W+p.X+p.W/2] }
	if at(0) != 1 || at(2) != 1 || at(3) != 0 || at(5) != 0 {
		t.Fatalf("převrácené buňky: %d %d %d %d", at(0), at(2), at(3), at(5))
	}
}

func TestComposeScrollCanvasAndFrame(t *testing.T) {
	lab := gridFixture(t)
	col := mustLoad(t, lab)
	sb := mustPlan(t, col, "name: g\nsource: {runs: ["+runGrid+"]}\nframe: {tiles: style, rows: model, page: 2x3, motion: rows}\noutput: {size: 270x480}\n")
	c := &Composer{LabDir: lab, SB: sb}
	img, err := c.Compose(0)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != sb.Layout.ExtW || b.Dy() != sb.Layout.H {
		t.Fatalf("plátno %v", b)
	}
	fr, err := c.Frame(0)
	if err != nil {
		t.Fatal(err)
	}
	if b := fr.Bounds(); b.Dx() != sb.Layout.W || b.Dy() != sb.Layout.H {
		t.Fatalf("snímek %v", b)
	}
	p := sb.Layout.Tiles[0].Pic
	if got := fr.RGBAAt(p.X+p.W/2, p.Y+p.H/2); got == colBackground {
		t.Fatal("dlaždice má obrázek")
	}
}

func TestValidateGrid(t *testing.T) {
	cases := map[string]string{
		"frame: {tiles: style, rows: model}":                          "jen s frame.page",
		"frame: {tiles: style, motion: rows}":                         "jen s frame.page",
		"frame: {page: 2x2}":                                          "chybí frame.tiles",
		"frame: {tiles: style, page: 2x2, cols: 3}":                   "frame.cols nejde",
		"frame: {tiles: style, page: 2x2, motion: cols}":              "potřebuje frame.rows",
		"frame: {tiles: style, page: 2x2, motion: rows}":              "jen s page 1xN",
		"frame: {tiles: style, rows: model, page: 2x2, motion: spin}": "čekám rows",
		"frame: {tiles: style, page: 0x2}":                            "1–20",
		"frame: {tiles: style, page: dva}":                            "ŘÁDKYxSLOUPCE",
	}
	for body, want := range cases {
		_, err := ParseRecipes([]byte("source: {runs: [a]}\n" + body + "\n"))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: čekám %q, chyba %v", body, want, err)
		}
	}
	// page round-trips as "RxC".
	rs, err := ParseRecipes([]byte("source: {runs: [a]}\nframe: {tiles: style, rows: model, page: 4x5, motion: none}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if rs[0].Frame.Page != (Page{4, 5}) || rs[0].Frame.Motion != "" {
		t.Fatalf("page %+v motion %q", rs[0].Frame.Page, rs[0].Frame.Motion)
	}
	y, _ := MarshalRecipe(rs[0])
	if !strings.Contains(string(y), "page: 4x5") {
		t.Fatalf("YAML:\n%s", y)
	}
}

func TestGridTemplatesPlan(t *testing.T) {
	col := mustLoad(t, gridFixture(t))
	p := mustPool(t, col, "", runGrid)
	for _, id := range []string{"pas", "matice", "stena"} {
		r, _ := FromTemplate(id, "t-"+id, Source{Runs: []string{runGrid}}, p)
		sb, err := Plan(col, r)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if !sb.Layout.Page {
			t.Fatalf("%s: stránkovaná mřížka", id)
		}
	}
}
