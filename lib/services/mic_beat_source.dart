import 'dart:async';
import 'dart:math' as math;

import 'package:record/record.dart';

import 'beat_tracker.dart';

enum MicState { off, listening, denied, failed }

/// The microphone feeding a [BeatTracker], and the mapping from the wall
/// clock to the tracker's audio timeline (the stream arrives in buffered
/// chunks, so audio time lags; the least-delayed chunk sets the offset).
class MicBeatSource {
  MicBeatSource({double hintBpm = 0})
    : tracker = BeatTracker(sampleRate: _sampleRate, hintBpm: hintBpm);

  static const _sampleRate = 44100;

  final BeatTracker tracker;
  final _recorder = AudioRecorder();
  final _wall = Stopwatch()..start();
  StreamSubscription<List<int>>? _sub;
  double? _offset; // wall seconds − audio seconds
  MicState state = MicState.off;
  String? error;

  double get _wallSeconds => _wall.elapsedMicroseconds / 1e6;

  /// Now on the tracker's timeline.
  double get now => _wallSeconds - (_offset ?? 0);

  double beatsNow() => tracker.beatsAt(now);

  void tap() => tracker.tap(now);

  Future<MicState> start() async {
    if (state == MicState.listening) return state;
    try {
      if (!await _recorder.hasPermission()) return state = MicState.denied;
      final stream = await _recorder.startStream(
        // Music, not speech: voice processing would pump the kick.
        const RecordConfig(
          encoder: AudioEncoder.pcm16bits,
          sampleRate: _sampleRate,
          numChannels: 1,
          autoGain: false,
          echoCancel: false,
          noiseSuppress: false,
        ),
      );
      // From here the timeline is audio time, which starts at 0 now; the
      // player restarts its loop when the microphone comes on.
      _offset = _wallSeconds;
      _sub = stream.listen(
        (bytes) {
          tracker.addPcm16(bytes);
          final o = _wallSeconds - tracker.audioTime;
          // Track the minimum, allowing a slow creep for clock drift.
          _offset = _offset == null ? o : math.min(o, _offset! + 2e-4);
        },
        onError: (Object e) {
          error = '$e';
          state = MicState.failed;
        },
      );
      return state = MicState.listening;
    } catch (e) {
      error = '$e';
      return state = MicState.failed;
    }
  }

  Future<void> dispose() async {
    await _sub?.cancel();
    try {
      await _recorder.stop();
    } catch (_) {}
    await _recorder.dispose();
  }
}
