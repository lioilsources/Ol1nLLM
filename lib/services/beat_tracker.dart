import 'dart:math' as math;
import 'dart:typed_data';

/// Live beat clock from microphone PCM — the app-side counterpart of the
/// lab's `time.sync` (tools/lab/internal/video/beats.go), but causal:
///
///  kick band (35–100 Hz) → energy per hop → onset strength (rises only)
///  → tempo by autocorrelation over the last [windowSeconds] (prior around
///  the pack's BPM against half/double time) → phase by a comb over the
///  onsets → a phase-locked clock that keeps running through breakdowns.
///
/// Times are seconds on one timeline: the audio fed in so far ([audioTime])
/// or, without a microphone, whatever the caller uses for [tap].
class BeatTracker {
  BeatTracker({
    this.sampleRate = 44100,
    this.hintBpm = 0,
    this.minBpm = 80,
    this.maxBpm = 180,
    this.windowSeconds = 6,
  }) : _period = 60 / (hintBpm > 0 ? hintBpm : 120) {
    _cap = (windowSeconds * sampleRate / _hop).ceil();
    _onset = Float64List(_cap);
    _hp = _Biquad.highPass(35, sampleRate);
    _lp1 = _Biquad.lowPass(100, sampleRate);
    _lp2 = _Biquad.lowPass(100, sampleRate);
  }

  final int sampleRate;

  /// Tempo the music is expected near (the pack's track); 0 = no idea.
  final double hintBpm;
  final double minBpm;
  final double maxBpm;
  final double windowSeconds;

  static const _hop = 256;
  static const _estimateEvery = 0.25; // s
  static const _lockHold = 2.0; // s a lock survives without a new estimate

  late final int _cap;
  late final Float64List _onset;
  late final _Biquad _hp, _lp1, _lp2;
  int _samples = 0;
  int _frames = 0;
  double _acc = 0;
  int _accN = 0;
  double _ref = 1e-9; // slowly decaying peak energy, for level independence
  double _prev = 0;
  int _sinceEstimate = 0;

  // The clock: beatsAt(t) = _base + (t - _anchor) / _period.
  double _period;
  double _anchor = 0;
  double _base = 0;
  double _bias = 0; // beats the tapped grid sits from the heard one
  double _lastLock = double.negativeInfinity;
  double? _pending;
  int _pendingCount = 0;
  final _taps = <double>[];

  /// 0–1: how periodic the kick is (autocorrelation at the beat).
  double confidence = 0;

  /// 0–1: current kick-band level, for a meter.
  double level = 0;

  /// Seconds of audio fed in so far.
  double get audioTime => _samples / sampleRate;

  double get bpm => 60 / _period;

  /// Whether the microphone set the clock within the last 2 s.
  bool get locked => audioTime - _lastLock < _lockHold;

  /// Continuous beat count at [t]: integers are beats.
  double beatsAt(double t) => _base + (t - _anchor) / _period;

  /// Feeds little-endian 16-bit mono PCM.
  void addPcm16(Uint8List bytes) {
    final data = ByteData.sublistView(bytes);
    final n = bytes.lengthInBytes ~/ 2;
    for (var i = 0; i < n; i++) {
      _sample(data.getInt16(i * 2, Endian.little) / 32768.0);
    }
  }

  /// Feeds samples in −1…1.
  void addSamples(List<double> samples) {
    for (final s in samples) {
      _sample(s);
    }
  }

  void _sample(double x) {
    _samples++;
    final y = _lp2.run(_lp1.run(_hp.run(x)));
    _acc += y * y;
    if (++_accN < _hop) return;
    _frame(_acc / _hop);
    _acc = 0;
    _accN = 0;
  }

  void _frame(double e) {
    // Peak follower with a ~3 s half-life: the onset measure does not care
    // how loud the room is.
    _ref = math.max(e, _ref * math.pow(0.5, _hop / sampleRate / 3));
    final c = math.log(1 + 100 * e / _ref);
    _onset[_frames % _cap] = math.max(0, c - _prev);
    _prev = c;
    _frames++;
    level = level * 0.7 + 0.3 * math.sqrt(e / _ref);
    if (++_sinceEstimate * _hop >= _estimateEvery * sampleRate) {
      _sinceEstimate = 0;
      _estimate();
    }
  }

  void _estimate() {
    final fr = sampleRate / _hop; // frames per second
    final n = math.min(_frames, _cap);
    if (n < 3 * fr || _ref < 1e-9) return;
    final x = Float64List(n);
    var mean = 0.0;
    for (var i = 0; i < n; i++) {
      x[i] = _onset[(_frames - n + i) % _cap];
      mean += x[i];
    }
    mean /= n;
    // The kick must be there now, not only earlier in the window: a
    // breakdown starts freewheeling within a second and a half.
    final recentN = (1.5 * fr).round();
    var recent = 0.0, recentMax = 0.0;
    for (var i = n - recentN; i < n; i++) {
      recent += x[i];
      recentMax = math.max(recentMax, x[i]);
    }
    // A kick lifts the compressed energy by ~1 or more; the slow drift of
    // a steady pad (the peak follower decaying) stays far below 0.2.
    if (recentMax < 0.2 || recent / recentN < 0.3 * mean) {
      confidence *= 0.5;
      return;
    }
    for (var i = 0; i < n; i++) {
      x[i] -= mean;
    }
    double r(int lag) {
      var s = 0.0;
      for (var i = lag; i < n; i++) {
        s += x[i] * x[i - lag];
      }
      return s / (n - lag);
    }

    final r0 = r(0);
    if (r0 <= 0) return;
    final lo = (fr * 60 / maxBpm).floor();
    final hi = (fr * 60 / minBpm).ceil();
    final center = hintBpm > 0 ? hintBpm : 120;
    final sigma = hintBpm > 0 ? 0.3 : 1.0; // octaves
    final score = <int, double>{};
    for (var lag = lo - 1; lag <= hi + 1; lag++) {
      final b = 60 * fr / lag;
      final w = math.exp(
        -0.5 * math.pow(math.log(b / center) / math.ln2 / sigma, 2),
      );
      final twice = 2 * lag < n ? r(2 * lag) : 0.0;
      score[lag] = (r(lag) + 0.5 * twice) * w;
    }
    var best = lo;
    for (var lag = lo; lag <= hi; lag++) {
      if (score[lag]! > score[best]!) best = lag;
    }
    final conf = (r(best) / r0).clamp(0.0, 1.0);
    confidence = confidence * 0.5 + conf * 0.5;
    if (conf < 0.08) return; // no steady kick (breakdown, talking): freewheel
    final lagF =
        best + _parabola(score[best - 1]!, score[best]!, score[best + 1]!);

    // Phase: the offset back from the newest frame whose comb of beats
    // collects the most onset, recent beats weighing more.
    double comb(double back) {
      var s = 0.0, w = 1.0;
      for (var p = n - 1 - back; p >= 0; p -= lagF) {
        final i = p.floor();
        final f = p - i;
        final v = x[i] + (i + 1 < n ? (x[i + 1] - x[i]) * f : 0);
        s += v * w;
        w *= 0.85;
      }
      return s;
    }

    final steps = lagF.ceil();
    final combs = [for (var k = 0; k < steps; k++) comb(k.toDouble())];
    var bk = 0;
    for (var k = 1; k < steps; k++) {
      if (combs[k] > combs[bk]) bk = k;
    }
    final back =
        bk +
        _parabola(
          combs[(bk - 1 + steps) % steps],
          combs[bk],
          combs[(bk + 1) % steps],
        );
    // Frame f holds the energy of samples [f*hop, (f+1)*hop); its onset is
    // the rise into it, so the beat starts at the frame's first sample.
    final beatFrame = _frames - 1 - back;
    _update(lagF / fr, beatFrame * _hop / sampleRate);
  }

  static double _parabola(double a, double b, double c) {
    final d = a - 2 * b + c;
    if (d >= 0) return 0;
    return (0.5 * (a - c) / d).clamp(-0.5, 0.5);
  }

  /// Moves the anchor to the latest beat at or before [t], so changing the
  /// period moves beat positions near now by little, never by many beats.
  void _rebase(double t) {
    final k = ((t - _anchor) / _period).floorToDouble();
    _anchor += k * _period;
    _base += k;
  }

  double _nearestBeat(double t) =>
      _anchor + ((t - _anchor) / _period).roundToDouble() * _period;

  void _update(double period, double beat) {
    final now = audioTime;
    var pullIn = !locked;
    _rebase(now);
    final rel = (period - _period) / _period;
    if (pullIn || rel.abs() < 0.06) {
      _period = pullIn ? period : _period + 0.2 * (period - _period);
      _pending = null;
    } else {
      // A different tempo has to be heard three times before it is taken.
      if (_pending != null && ((period - _pending!) / _pending!).abs() < 0.03) {
        _pendingCount++;
      } else {
        _pending = period;
        _pendingCount = 1;
      }
      if (_pendingCount >= 3) {
        _period = period;
        _pending = null;
        pullIn = true; // new tempo: take its phase outright too
      }
    }
    final heard = beat + _bias * _period;
    final err = heard - _nearestBeat(heard);
    _anchor += (pullIn ? 1.0 : 0.3) * err;
    _lastLock = now;
  }

  /// A tap on the beat at [t]. Locked to the microphone, taps only shift
  /// the phase (the kick heard may sit off the beat that matters); without
  /// it, two or more taps set the tempo too.
  void tap(double t) {
    if (_taps.isNotEmpty && t - _taps.last > 2.5) _taps.clear();
    _taps.add(t);
    if (_taps.length > 8) _taps.removeAt(0);
    _rebase(t);
    final err = t - _nearestBeat(t);
    if (locked) {
      _bias += 0.5 * err / _period;
      _bias -= _bias.roundToDouble(); // −0.5…0.5
      _anchor += err;
      return;
    }
    if (_taps.length >= 2) {
      final gaps = [
        for (var i = 1; i < _taps.length; i++) _taps[i] - _taps[i - 1],
      ]..sort();
      final g = gaps[gaps.length ~/ 2];
      if (g >= 60 / maxBpm * 0.9 && g <= 60 / minBpm * 1.1) _period = g;
    }
    _anchor = t;
    _base = _base.roundToDouble();
  }

  /// Forgets the tapped phase shift.
  void resetBias() => _bias = 0;
}

/// RBJ cookbook biquad, Q = 1/√2.
class _Biquad {
  _Biquad._(this.b0, this.b1, this.b2, this.a1, this.a2);

  factory _Biquad.lowPass(double f, int sr) {
    final w = 2 * math.pi * f / sr,
        c = math.cos(w),
        al = math.sin(w) / math.sqrt2;
    final a0 = 1 + al;
    return _Biquad._(
      (1 - c) / 2 / a0,
      (1 - c) / a0,
      (1 - c) / 2 / a0,
      -2 * c / a0,
      (1 - al) / a0,
    );
  }

  factory _Biquad.highPass(double f, int sr) {
    final w = 2 * math.pi * f / sr,
        c = math.cos(w),
        al = math.sin(w) / math.sqrt2;
    final a0 = 1 + al;
    return _Biquad._(
      (1 + c) / 2 / a0,
      -(1 + c) / a0,
      (1 + c) / 2 / a0,
      -2 * c / a0,
      (1 - al) / a0,
    );
  }

  final double b0, b1, b2, a1, a2;
  double _x1 = 0, _x2 = 0, _y1 = 0, _y2 = 0;

  double run(double x) {
    final y = b0 * x + b1 * _x1 + b2 * _x2 - a1 * _y1 - a2 * _y2;
    _x2 = _x1;
    _x1 = x;
    _y2 = _y1;
    _y1 = y;
    return y;
  }
}
