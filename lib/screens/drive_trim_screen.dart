import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:video_player/video_player.dart';

import '../core/constants/theme.dart';
import '../models/video_scene.dart';

/// The section of the user's clip that drives the animation („Podle videa").
class DriveSelection {
  const DriveSelection({
    required this.start,
    required this.seconds,
    required this.audio,
  });

  final double start;
  final double seconds;
  final bool audio;
}

/// Default section for a clip of [duration] seconds: from the start, as long
/// as the server allows. Null when the clip is shorter than the minimum.
DriveSelection? defaultDriveSelection(double duration, VideoDriveSpec spec) {
  if (duration + 0.01 < spec.minSeconds) return null;
  return DriveSelection(
    start: 0,
    seconds: duration < spec.maxSeconds ? duration : spec.maxSeconds,
    audio: spec.audio,
  );
}

/// Clamp a section into the clip and the server's limits: [start] wins, the
/// length shrinks to what is left of the clip.
DriveSelection clampDriveSelection(
  DriveSelection s,
  double duration,
  VideoDriveSpec spec,
) {
  final start = s.start.clamp(0.0, (duration - spec.minSeconds).clamp(0.0, double.infinity));
  final room = duration - start;
  final maxLen = room < spec.maxSeconds ? room : spec.maxSeconds;
  final seconds = s.seconds.clamp(spec.minSeconds, maxLen < spec.minSeconds ? spec.minSeconds : maxLen);
  return DriveSelection(start: start.toDouble(), seconds: seconds.toDouble(), audio: s.audio);
}

/// Pick the section of [video] whose motion the figure will copy: a looping
/// preview of just that section, start and length within [spec], the clip's
/// own sound on or off, and the render estimate. Returns the selection, or
/// null when the user backs out.
class DriveTrimScreen extends StatefulWidget {
  const DriveTrimScreen({super.key, required this.video, required this.spec});

  final File video;
  final VideoDriveSpec spec;

  @override
  State<DriveTrimScreen> createState() => _DriveTrimScreenState();
}

class _DriveTrimScreenState extends State<DriveTrimScreen> {
  late final VideoPlayerController _player = VideoPlayerController.file(widget.video);
  DriveSelection? _sel;
  double _duration = 0;
  String? _error;
  Timer? _loop;

  VideoDriveSpec get _spec => widget.spec;

  @override
  void initState() {
    super.initState();
    _init();
  }

  Future<void> _init() async {
    try {
      await _player.initialize();
    } catch (e) {
      if (mounted) setState(() => _error = 'Video nejde přehrát: $e');
      return;
    }
    if (!mounted) return;
    _duration = _player.value.duration.inMilliseconds / 1000;
    if (_duration > _spec.maxSourceSeconds + 0.5) {
      setState(() => _error =
          'Video má ${_duration.round()} s, server bere nejvýš '
          '${_spec.maxSourceSeconds.round()} s. Zkrať ho ve Fotkách.');
      return;
    }
    final sel = defaultDriveSelection(_duration, _spec);
    if (sel == null) {
      setState(() => _error =
          'Video je kratší než ${_spec.minSeconds.toStringAsFixed(0)} s.');
      return;
    }
    await _player.setLooping(false);
    setState(() => _sel = sel);
    await _player.play();
    // The preview plays just the chosen section, over and over.
    _loop = Timer.periodic(const Duration(milliseconds: 100), (_) {
      final s = _sel;
      if (s == null || !_player.value.isInitialized) return;
      final pos = _player.value.position.inMilliseconds / 1000;
      if (pos >= s.start + s.seconds || pos < s.start - 0.3 || !_player.value.isPlaying) {
        _player.seekTo(Duration(milliseconds: (s.start * 1000).round()));
        if (!_player.value.isPlaying) _player.play();
      }
    });
  }

  @override
  void dispose() {
    _loop?.cancel();
    _player.dispose();
    super.dispose();
  }

  void _update(DriveSelection s) {
    final c = clampDriveSelection(s, _duration, _spec);
    final restart = c.start != _sel?.start;
    setState(() => _sel = c);
    if (restart) _player.seekTo(Duration(milliseconds: (c.start * 1000).round()));
  }

  String _s(double v) => v.toStringAsFixed(1).replaceAll('.', ',');

  @override
  Widget build(BuildContext context) {
    final sel = _sel;
    return Scaffold(
      backgroundColor: AppTheme.background,
      appBar: AppBar(title: const Text('Podle videa')),
      body: SafeArea(
        child: _error != null
            ? Center(
                child: Padding(
                  padding: const EdgeInsets.all(24),
                  child: Text(
                    _error!,
                    textAlign: TextAlign.center,
                    style: const TextStyle(color: AppTheme.textPrimary, height: 1.4),
                  ),
                ),
              )
            : sel == null
            ? const Center(child: CircularProgressIndicator())
            : ListView(
                padding: const EdgeInsets.all(16),
                children: [
                  ClipRRect(
                    borderRadius: BorderRadius.circular(12),
                    child: ConstrainedBox(
                      constraints: BoxConstraints(
                        maxHeight: MediaQuery.sizeOf(context).height * 0.45,
                      ),
                      child: AspectRatio(
                        aspectRatio: _player.value.aspectRatio,
                        child: VideoPlayer(_player),
                      ),
                    ),
                  ),
                  const SizedBox(height: 12),
                  const Text(
                    'Postava z obrázku zopakuje pohyb člověka z vybraného úseku. '
                    'Nejlíp funguje jedna osoba, celá v záběru, a klidná kamera.',
                    style: TextStyle(color: AppTheme.textSecondary, height: 1.4),
                  ),
                  const SizedBox(height: 16),
                  Text(
                    'Začátek: ${_s(sel.start)} s',
                    style: const TextStyle(color: AppTheme.textPrimary),
                  ),
                  Slider(
                    value: sel.start,
                    max: (_duration - _spec.minSeconds).clamp(0.01, double.infinity),
                    onChanged: _duration - _spec.minSeconds <= 0.01
                        ? null
                        : (v) => _update(DriveSelection(start: v, seconds: sel.seconds, audio: sel.audio)),
                  ),
                  Text(
                    'Délka: ${_s(sel.seconds)} s  (${_s(sel.start)}–${_s(sel.start + sel.seconds)} s)',
                    style: const TextStyle(color: AppTheme.textPrimary),
                  ),
                  Slider(
                    value: sel.seconds,
                    min: _spec.minSeconds,
                    max: () {
                      final room = _duration - sel.start;
                      final m = room < _spec.maxSeconds ? room : _spec.maxSeconds;
                      return m <= _spec.minSeconds ? _spec.minSeconds + 0.01 : m;
                    }(),
                    onChanged: (v) => _update(DriveSelection(start: sel.start, seconds: v, audio: sel.audio)),
                  ),
                  if (_spec.audio)
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      title: const Text(
                        'Zvuk z videa',
                        style: TextStyle(color: AppTheme.textPrimary),
                      ),
                      value: sel.audio,
                      onChanged: (v) => setState(
                        () => _sel = DriveSelection(start: sel.start, seconds: sel.seconds, audio: v),
                      ),
                    ),
                  const SizedBox(height: 8),
                  FilledButton.icon(
                    onPressed: () => Navigator.of(context).pop(sel),
                    icon: const Icon(Icons.play_arrow),
                    label: Text('Rozhýbat · ~${_spec.minutesFor(sel.seconds)} min'),
                  ),
                ],
              ),
      ),
    );
  }
}
