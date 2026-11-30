import 'dart:async';
import 'dart:io';
import 'dart:math' as math;

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/scheduler.dart';
import 'package:flutter/services.dart';
import 'package:wakelock_plus/wakelock_plus.dart';

import '../core/constants/theme.dart';
import '../models/beat_pack.dart';
import '../services/beat_pack_store.dart';
import '../services/mic_beat_source.dart';

/// Beat player: strobe videos from the lab (`lab video pack`) played as
/// their slides, cut on the beats the microphone hears.
class BeatPlayerScreen extends StatefulWidget {
  const BeatPlayerScreen({super.key, this.store});

  final BeatPackStore? store;

  @override
  State<BeatPlayerScreen> createState() => _BeatPlayerScreenState();
}

class _BeatPlayerScreenState extends State<BeatPlayerScreen> {
  late final BeatPackStore _store = widget.store ?? BeatPackStore();
  List<BeatPackEntry>? _packs;
  bool _importing = false;

  @override
  void initState() {
    super.initState();
    _reload();
  }

  Future<void> _reload() async {
    final packs = await _store.list();
    if (mounted) setState(() => _packs = packs);
  }

  Future<void> _import() async {
    // .beatpack has no system file type: any file, checked on import.
    final file = await FilePicker.pickFile(type: FileType.any);
    final path = file?.path;
    if (path == null) return;
    setState(() => _importing = true);
    try {
      final e = await _store.import(path);
      await _reload();
      _snack(
        'Naimportováno: ${e.manifest.name} (${e.manifest.slides.length} snímků)',
      );
    } on FormatException catch (e) {
      _snack(e.message);
    } finally {
      if (mounted) setState(() => _importing = false);
    }
  }

  Future<void> _delete(BeatPackEntry e) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (c) => AlertDialog(
        title: Text('Smazat ${e.manifest.name}?'),
        content: const Text('Balíček zmizí z telefonu, v labu zůstane.'),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(c, false),
            child: const Text('Zrušit'),
          ),
          TextButton(
            onPressed: () => Navigator.pop(c, true),
            child: const Text('Smazat'),
          ),
        ],
      ),
    );
    if (ok != true) return;
    await _store.delete(e);
    await _reload();
  }

  void _snack(String msg) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(msg)));
  }

  @override
  Widget build(BuildContext context) {
    final packs = _packs;
    return Scaffold(
      backgroundColor: AppTheme.background,
      appBar: AppBar(
        title: const Text('Beat přehrávač'),
        actions: [
          IconButton(
            icon: _importing
                ? const SizedBox(
                    width: 20,
                    height: 20,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  )
                : const Icon(Icons.file_open_outlined),
            tooltip: 'Importovat balíček',
            onPressed: _importing ? null : _import,
          ),
        ],
      ),
      body: packs == null
          ? const Center(child: CircularProgressIndicator())
          : packs.isEmpty
          ? const _EmptyHint()
          : ListView.builder(
              itemCount: packs.length,
              itemBuilder: (_, i) {
                final e = packs[i];
                final m = e.manifest;
                return ListTile(
                  leading: ClipRRect(
                    borderRadius: BorderRadius.circular(6),
                    child: Image.file(
                      File(e.slidePath(0)),
                      width: 40,
                      height: 64,
                      fit: BoxFit.cover,
                      cacheWidth: 80,
                    ),
                  ),
                  title: Text(m.name),
                  subtitle: Text(
                    '${m.slides.length} snímků · ${m.parts.length} dílů'
                    '${m.bpm > 0 ? ' · ${m.bpm.round()} BPM' : ''}',
                    style: const TextStyle(color: AppTheme.textSecondary),
                  ),
                  trailing: IconButton(
                    icon: const Icon(Icons.delete_outline),
                    tooltip: 'Smazat',
                    onPressed: () => _delete(e),
                  ),
                  onTap: () => Navigator.of(context).push(
                    MaterialPageRoute(builder: (_) => BeatPlayerView(pack: e)),
                  ),
                );
              },
            ),
    );
  }
}

class _EmptyHint extends StatelessWidget {
  const _EmptyHint();

  @override
  Widget build(BuildContext context) => const Padding(
    padding: EdgeInsets.all(24),
    child: Center(
      child: Text(
        'Zatím tu nic není.\n\n'
        'V labu z receptu stroboskopu udělej balíček:\n'
        'lab video pack recept.yaml\n\n'
        'Soubor .beatpack pošli AirDropem do Souborů a otevři ho '
        'tlačítkem nahoře. Přehrávač pak střídá snímky na beat, '
        'který slyší mikrofon.',
        textAlign: TextAlign.center,
        style: TextStyle(color: AppTheme.textSecondary, height: 1.4),
      ),
    ),
  );
}

/// Full-screen playback of one pack.
class BeatPlayerView extends StatefulWidget {
  const BeatPlayerView({super.key, required this.pack});

  final BeatPackEntry pack;

  @override
  State<BeatPlayerView> createState() => _BeatPlayerViewState();
}

class _BeatPlayerViewState extends State<BeatPlayerView>
    with SingleTickerProviderStateMixin {
  late final MicBeatSource _src = MicBeatSource(hintBpm: _man.bpm);
  late final Ticker _ticker = createTicker(_tick);
  BeatPackManifest get _man => widget.pack.manifest;

  int _part = -1; // −1 = every part in a row
  late BeatSchedule _schedule = _scheduleFor(_part);
  double _startBeat = 0;
  double _shown = double.negativeInfinity;
  SlideAt _at = const SlideAt(0, 0);
  bool _controls = true;
  Timer? _hide;
  int _flash = 0; // tap feedback, frames left

  BeatSchedule _scheduleFor(int part) => part < 0
      ? BeatSchedule(_man.slides, from: 0, to: _man.slides.length)
      : BeatSchedule(
          _man.slides,
          from: _man.parts[part].from,
          to: _man.parts[part].to,
        );

  @override
  void initState() {
    super.initState();
    SystemChrome.setEnabledSystemUIMode(SystemUiMode.immersiveSticky);
    WakelockPlus.enable();
    _restart();
    _ticker.start();
    _src.start().then((_) {
      if (!mounted) return;
      _restart(); // the timeline switched to audio time
      setState(() {});
    });
    _showControls();
  }

  @override
  void dispose() {
    _hide?.cancel();
    _ticker.dispose();
    _src.dispose();
    WakelockPlus.disable();
    SystemChrome.setEnabledSystemUIMode(SystemUiMode.edgeToEdge);
    super.dispose();
  }

  /// The loop starts on the next beat.
  void _restart() {
    _startBeat = _src.beatsNow().ceilToDouble();
    _shown = double.negativeInfinity;
  }

  void _tick(Duration _) {
    // Never back: a phase correction that pulls the clock back holds the
    // picture instead of flashing the previous one.
    final pos = math.max(_shown, _src.beatsNow() - _startBeat);
    _shown = pos;
    final at = pos < 0 ? SlideAt(_schedule.from, 0) : _schedule.at(pos);
    final fading = _man.slides[at.index].fade > 0;
    if (at.index != _at.index || fading || _flash > 0 || _controls) {
      if (at.index != _at.index) _precache(at.index);
      if (_flash > 0) _flash--;
      setState(() => _at = at);
    }
  }

  void _precache(int i) {
    for (var k = 1; k <= 4; k++) {
      final j =
          _schedule.from +
          (i - _schedule.from + k) % (_schedule.to - _schedule.from);
      precacheImage(FileImage(File(widget.pack.slidePath(j))), context);
    }
  }

  void _onTap() {
    _src.tap();
    _flash = 6;
  }

  void _showControls() {
    _hide?.cancel();
    setState(() => _controls = true);
    _hide = Timer(const Duration(seconds: 5), () {
      if (mounted) setState(() => _controls = false);
    });
  }

  void _choosePart(int part) {
    setState(() {
      _part = part;
      _schedule = _scheduleFor(part);
      _restart();
    });
    _showControls();
  }

  @override
  Widget build(BuildContext context) {
    final slide = _man.slides[_at.index];
    final next = _at.index + 1 < _schedule.to ? _at.index + 1 : _schedule.from;
    final mix = slide.fade > 0 && _at.phase > 1 - slide.fade
        ? ((_at.phase - (1 - slide.fade)) / slide.fade).clamp(0.0, 1.0)
        : 0.0;
    return Scaffold(
      backgroundColor: Colors.black,
      body: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTapDown: (_) => _onTap(),
        onLongPress: _showControls,
        child: Stack(
          fit: StackFit.expand,
          children: [
            Image.file(
              File(widget.pack.slidePath(_at.index)),
              fit: BoxFit.contain,
              gaplessPlayback: true,
            ),
            if (mix > 0)
              Opacity(
                opacity: mix,
                child: Image.file(
                  File(widget.pack.slidePath(next)),
                  fit: BoxFit.contain,
                  gaplessPlayback: true,
                ),
              ),
            if (_flash > 0)
              const Positioned(
                top: 0,
                left: 0,
                right: 0,
                child: LinearProgressIndicator(value: 1, minHeight: 3),
              ),
            AnimatedOpacity(
              opacity: _controls ? 1 : 0,
              duration: const Duration(milliseconds: 250),
              child: IgnorePointer(ignoring: !_controls, child: _bar(context)),
            ),
          ],
        ),
      ),
    );
  }

  Widget _bar(BuildContext context) {
    final t = _src.tracker;
    final (IconData icon, Color color, String status) = switch (_src.state) {
      MicState.listening when t.locked => (
        Icons.mic,
        AppTheme.accent,
        'slyším beat',
      ),
      MicState.listening => (
        Icons.mic_none,
        AppTheme.textSecondary,
        'běží v tempu, čekám na kopák',
      ),
      MicState.denied => (
        Icons.mic_off,
        Colors.redAccent,
        'bez mikrofonu (povol v Nastavení) — ťukej do rytmu',
      ),
      MicState.failed => (
        Icons.mic_off,
        Colors.redAccent,
        'mikrofon nejde — ťukej do rytmu',
      ),
      MicState.off => (
        Icons.mic_none,
        AppTheme.textSecondary,
        'spouštím mikrofon…',
      ),
    };
    final partName = _part < 0 ? 'všechny díly' : _man.parts[_part].name;
    return Align(
      alignment: Alignment.bottomCenter,
      child: SafeArea(
        child: Container(
          margin: const EdgeInsets.all(12),
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
          decoration: BoxDecoration(
            color: Colors.black.withValues(alpha: 0.7),
            borderRadius: BorderRadius.circular(14),
          ),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(
                children: [
                  IconButton(
                    icon: const Icon(Icons.arrow_back),
                    tooltip: 'Zpět',
                    onPressed: () => Navigator.of(context).pop(),
                  ),
                  Icon(icon, color: color, size: 20),
                  const SizedBox(width: 6),
                  Text(
                    '${t.bpm.toStringAsFixed(1)} BPM',
                    style: const TextStyle(
                      fontFeatures: [FontFeature.tabularFigures()],
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: LinearProgressIndicator(
                      value: t.level.clamp(0.0, 1.0),
                      minHeight: 4,
                      backgroundColor: Colors.white12,
                    ),
                  ),
                  PopupMenuButton<int>(
                    tooltip: 'Díl',
                    icon: const Icon(Icons.playlist_play),
                    onSelected: _choosePart,
                    itemBuilder: (_) => [
                      const PopupMenuItem(
                        value: -1,
                        child: Text('Všechny díly za sebou'),
                      ),
                      for (var i = 0; i < _man.parts.length; i++)
                        PopupMenuItem(
                          value: i,
                          child: Text(_man.parts[i].name),
                        ),
                    ],
                  ),
                  IconButton(
                    icon: const Icon(Icons.restart_alt),
                    tooltip: 'Zapomenout posun z ťukání',
                    onPressed: () {
                      t.resetBias();
                      _showControls();
                    },
                  ),
                ],
              ),
              Padding(
                padding: const EdgeInsets.fromLTRB(8, 0, 8, 4),
                child: Text(
                  '$status · $partName · ťukni na beat = srovnat, '
                  'podrž = ovládání',
                  style: const TextStyle(
                    color: AppTheme.textSecondary,
                    fontSize: 12,
                  ),
                  textAlign: TextAlign.center,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
