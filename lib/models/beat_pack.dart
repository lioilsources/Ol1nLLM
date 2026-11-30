/// A beat pack: the slides of a lab strobe video (`lab video pack`) and how
/// many beats each one holds. The beat player shows them on the beats it
/// hears, so the cuts land where the render put them on the track's kick.
library;

const kBeatPackFormat = 'ol1n-beatpack';

class BeatPackSlide {
  const BeatPackSlide({
    required this.file,
    required this.beats,
    this.fade = 0,
    this.title = '',
  });

  /// Path inside the pack (`slides/00001.jpg`).
  final String file;

  /// How long the slide holds, in beats (0.25 = a sixteenth, 4 = a bar).
  final double beats;

  /// Share of the slide spent crossfading into the next one (0 = hard cut).
  final double fade;
  final String title;

  factory BeatPackSlide.fromJson(Map<String, dynamic> j) => BeatPackSlide(
    file: j['file'] as String,
    beats: ((j['beats'] as num?)?.toDouble() ?? 1).clamp(0.25, 64.0),
    fade: ((j['fade'] as num?)?.toDouble() ?? 0).clamp(0.0, 1.0),
    title: j['title'] as String? ?? '',
  );
}

/// One video of the storyboard: slides [from, to).
class BeatPackPart {
  const BeatPackPart({
    required this.name,
    required this.from,
    required this.to,
  });

  final String name;
  final int from;
  final int to;

  factory BeatPackPart.fromJson(Map<String, dynamic> j) => BeatPackPart(
    name: j['name'] as String? ?? '',
    from: (j['from'] as num).toInt(),
    to: (j['to'] as num).toInt(),
  );
}

class BeatPackManifest {
  const BeatPackManifest({
    required this.name,
    required this.width,
    required this.height,
    required this.bpm,
    required this.parts,
    required this.slides,
  });

  final String name;
  final int width;
  final int height;

  /// Tempo of the track the lab synced the slides to (0 = none). The tracker
  /// prefers tempos near it, against picking half or double time.
  final double bpm;
  final List<BeatPackPart> parts;
  final List<BeatPackSlide> slides;

  /// Throws [FormatException] for anything that is not a beat pack.
  factory BeatPackManifest.fromJson(Map<String, dynamic> j) {
    if (j['format'] != kBeatPackFormat) {
      throw const FormatException('Tohle není beat balíček z labu.');
    }
    final slides = [
      for (final s in (j['slides'] as List? ?? const []))
        BeatPackSlide.fromJson(s as Map<String, dynamic>),
    ];
    if (slides.isEmpty) {
      throw const FormatException('Balíček nemá žádné snímky.');
    }
    final parts =
        [
              for (final p in (j['parts'] as List? ?? const []))
                BeatPackPart.fromJson(p as Map<String, dynamic>),
            ]
            .where((p) => p.from >= 0 && p.to <= slides.length && p.from < p.to)
            .toList();
    return BeatPackManifest(
      name: j['name'] as String? ?? 'beat',
      width: (j['width'] as num?)?.toInt() ?? 720,
      height: (j['height'] as num?)?.toInt() ?? 1280,
      bpm: (j['bpm'] as num?)?.toDouble() ?? 0,
      parts: parts.isEmpty
          ? [BeatPackPart(name: 'vše', from: 0, to: slides.length)]
          : parts,
      slides: slides,
    );
  }
}

/// Where in a run of slides a beat position falls.
class SlideAt {
  const SlideAt(this.index, this.phase);

  /// Index into the pack's slides.
  final int index;

  /// 0–1 through the slide.
  final double phase;
}

/// Slides [from, to) laid out on the beat axis, looping.
class BeatSchedule {
  BeatSchedule(
    List<BeatPackSlide> slides, {
    required this.from,
    required this.to,
  }) : assert(from < to) {
    _starts = [0];
    for (var i = from; i < to; i++) {
      _starts.add(_starts.last + slides[i].beats);
    }
  }

  final int from;
  final int to;
  late final List<double> _starts;

  /// Beats of one pass through the slides.
  double get length => _starts.last;

  /// The slide at [beats] beats after the start of the loop.
  SlideAt at(double beats) {
    var b = beats % length;
    if (b < 0) b += length;
    // Last start <= b.
    var lo = 0, hi = _starts.length - 2;
    while (lo < hi) {
      final mid = (lo + hi + 1) >> 1;
      if (_starts[mid] <= b) {
        lo = mid;
      } else {
        hi = mid - 1;
      }
    }
    final span = _starts[lo + 1] - _starts[lo];
    return SlideAt(
      from + lo,
      span > 0 ? ((b - _starts[lo]) / span).clamp(0.0, 1.0) : 0,
    );
  }
}
