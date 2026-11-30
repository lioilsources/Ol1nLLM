import 'dart:math' as math;
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:ol1n_llm/services/beat_tracker.dart';

const _sr = 22050;

/// Four-on-the-floor: a pitched-down kick on every beat from [first], an
/// offbeat bass at 110 Hz, hats, and room noise. [bpmAt] may change tempo.
Float64List _techno(
  double seconds, {
  required double Function(double t) bpmAt,
  double first = 0.137,
  double kick = 0.8,
  double bass = 0.25,
  int seed = 1,
}) {
  final rnd = math.Random(seed);
  final out = Float64List((seconds * _sr).round());
  // Beat times, integrating the tempo.
  final beats = <double>[];
  for (var t = first; t < seconds; t += 60 / bpmAt(t)) {
    beats.add(t);
  }
  for (var b = 0; b < beats.length; b++) {
    final t0 = beats[b];
    final next = b + 1 < beats.length ? beats[b + 1] : t0 + 60 / bpmAt(t0);
    final off = (t0 + next) / 2;
    for (var i = 0; i < (0.25 * _sr).round(); i++) {
      final dt = i / _sr;
      final kIdx = ((t0 + dt) * _sr).round();
      if (kIdx < out.length) {
        // 150 → 50 Hz sweep, fast decay.
        final f = 50 + 100 * math.exp(-dt * 40);
        out[kIdx] += kick * math.exp(-dt * 12) * math.sin(2 * math.pi * f * dt);
      }
      final bIdx = ((off + dt) * _sr).round();
      if (bIdx < out.length && dt < 0.15) {
        out[bIdx] +=
            bass * math.exp(-dt * 20) * math.sin(2 * math.pi * 110 * dt);
        out[bIdx] +=
            0.2 * math.exp(-dt * 80) * (rnd.nextDouble() * 2 - 1); // hat
      }
    }
  }
  for (var i = 0; i < out.length; i++) {
    out[i] += 0.02 * (rnd.nextDouble() * 2 - 1);
  }
  return out;
}

/// Feeds in 20 ms chunks, as the microphone stream would.
void _feed(BeatTracker t, Float64List s, {int from = 0, int? to}) {
  final end = to ?? s.length;
  const chunk = _sr ~/ 50;
  for (var i = from; i < end; i += chunk) {
    t.addSamples(s.sublist(i, math.min(end, i + chunk)));
  }
}

/// How far (in beats) the clock's beat is from the true one at [t].
double _phaseError(BeatTracker t, double trueBeat) {
  final b = t.beatsAt(trueBeat);
  return b - b.roundToDouble();
}

void main() {
  test('locks onto 126 BPM and the kick, not the offbeat bass', () {
    final s = _techno(12, bpmAt: (_) => 126);
    final t = BeatTracker(sampleRate: _sr, hintBpm: 126);
    _feed(t, s);
    expect(t.locked, isTrue);
    expect(t.bpm, closeTo(126, 1));
    // A kick near the end: 0.137 + k * 60/126.
    final k = ((11.5 - 0.137) / (60 / 126)).floor();
    expect(_phaseError(t, 0.137 + k * 60 / 126).abs(), lessThan(0.06));
  });

  test('finds the tempo without a hint', () {
    final s = _techno(12, bpmAt: (_) => 132, seed: 2);
    final t = BeatTracker(sampleRate: _sr);
    _feed(t, s);
    expect(t.bpm, closeTo(132, 1.5));
  });

  test('follows a tempo change', () {
    final s = _techno(24, bpmAt: (x) => x < 10 ? 120 : 130, seed: 3);
    final t = BeatTracker(sampleRate: _sr, hintBpm: 124);
    _feed(t, s);
    expect(t.bpm, closeTo(130, 1.5));
  });

  test('keeps running through a breakdown', () {
    final s = _techno(10, bpmAt: (_) => 128, seed: 4);
    final t = BeatTracker(sampleRate: _sr, hintBpm: 128);
    _feed(t, s);
    // 8 s of a pad without kick.
    final pad = Float64List(8 * _sr);
    for (var i = 0; i < pad.length; i++) {
      pad[i] = 0.2 * math.sin(2 * math.pi * 330 * i / _sr);
    }
    t.addSamples(pad);
    // The old kicks leave the window over 6 s; after that it freewheels.
    expect(t.locked, isFalse);
    expect(t.bpm, closeTo(128, 1));
    // The grid still sits on where the kick would be.
    final k = ((17.5 - 0.137) / (60 / 128)).floor();
    expect(_phaseError(t, 0.137 + k * 60 / 128).abs(), lessThan(0.08));
  });

  test('beat count never jumps by whole beats when the tempo is refined', () {
    final s = _techno(16, bpmAt: (_) => 126, seed: 5);
    final t = BeatTracker(sampleRate: _sr, hintBpm: 120);
    const chunk = _sr ~/ 50;
    double? last;
    for (var i = 0; i < s.length; i += chunk) {
      t.addSamples(s.sublist(i, math.min(s.length, i + chunk)));
      final now = t.beatsAt(t.audioTime);
      if (last != null && t.audioTime > 4) {
        final step = now - last;
        expect(step, inInclusiveRange(-0.6, 0.7), reason: 'at ${t.audioTime}');
      }
      last = now;
    }
  });

  test('taps set tempo and phase without a microphone', () {
    final t = BeatTracker(sampleRate: _sr);
    for (var i = 0; i < 6; i++) {
      t.tap(10 + i * 0.5);
    }
    expect(t.bpm, closeTo(120, 0.01));
    expect(_phaseError(t, 13.5).abs(), lessThan(1e-6));
  });

  test('PCM16 input decodes like samples', () {
    final s = _techno(8, bpmAt: (_) => 126, seed: 6);
    final pcm = Uint8List(s.length * 2);
    final bd = ByteData.sublistView(pcm);
    for (var i = 0; i < s.length; i++) {
      bd.setInt16(
        i * 2,
        (s[i].clamp(-1.0, 1.0) * 32767).round(),
        Endian.little,
      );
    }
    final t = BeatTracker(sampleRate: _sr, hintBpm: 126)..addPcm16(pcm);
    expect(t.bpm, closeTo(126, 1));
  });
}
