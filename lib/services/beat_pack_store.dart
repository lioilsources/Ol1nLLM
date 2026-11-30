import 'dart:convert';
import 'dart:io';
import 'dart:isolate';

import 'package:archive/archive_io.dart';
import 'package:path_provider/path_provider.dart';

import '../models/beat_pack.dart';

/// An imported pack, unpacked on disk.
class BeatPackEntry {
  const BeatPackEntry({
    required this.id,
    required this.dir,
    required this.manifest,
  });

  final String id;
  final String dir;
  final BeatPackManifest manifest;

  String slidePath(int i) => '$dir/${manifest.slides[i].file}';
}

/// Beat packs (`lab video pack`) imported into the app: each unpacked into
/// its own folder under documents/beatpacks, the folder is the record.
class BeatPackStore {
  BeatPackStore({Future<Directory> Function()? root}) : _rootFn = root;

  final Future<Directory> Function()? _rootFn;

  Future<Directory> _root() async {
    final base = _rootFn != null
        ? await _rootFn()
        : Directory(
            '${(await getApplicationDocumentsDirectory()).path}/beatpacks',
          );
    await base.create(recursive: true);
    return base;
  }

  /// Newest first; folders that do not read as a pack are skipped.
  Future<List<BeatPackEntry>> list() async {
    final root = await _root();
    final out = <BeatPackEntry>[];
    await for (final e in root.list()) {
      if (e is! Directory || e.path.endsWith('.part')) continue;
      try {
        out.add(await _open(e));
      } catch (_) {}
    }
    out.sort((a, b) => b.id.compareTo(a.id));
    return out;
  }

  Future<BeatPackEntry> _open(Directory dir) async {
    final m = jsonDecode(
      await File('${dir.path}/manifest.json').readAsString(),
    );
    return BeatPackEntry(
      id: dir.uri.pathSegments.where((s) => s.isNotEmpty).last,
      dir: dir.path,
      manifest: BeatPackManifest.fromJson(m as Map<String, dynamic>),
    );
  }

  /// Unpacks a .beatpack (a zip) and checks it is whole. Throws
  /// [FormatException] with a message for the user when it is not a pack.
  Future<BeatPackEntry> import(String zipPath) async {
    final root = await _root();
    final stamp = DateTime.now()
        .toUtc()
        .toIso8601String()
        .replaceAll(RegExp(r'[^0-9]'), '')
        .substring(0, 14);
    final tmp = Directory('${root.path}/$stamp.part');
    if (await tmp.exists()) await tmp.delete(recursive: true);
    try {
      // Hundreds of JPEGs: off the UI isolate.
      await Isolate.run(() async {
        final input = InputFileStream(zipPath);
        try {
          final archive = ZipDecoder().decodeStream(input);
          await extractArchiveToDisk(archive, tmp.path);
        } finally {
          await input.close();
        }
      });
      final mf = File('${tmp.path}/manifest.json');
      if (!await mf.exists()) {
        throw const FormatException(
          'Tohle není beat balíček z labu (chybí manifest.json).',
        );
      }
      final man = BeatPackManifest.fromJson(
        jsonDecode(await mf.readAsString()) as Map<String, dynamic>,
      );
      for (final s in man.slides) {
        if (!await File('${tmp.path}/${s.file}').exists()) {
          throw FormatException('Balíček je neúplný, chybí ${s.file}.');
        }
      }
      final slug = man.name.replaceAll(RegExp(r'[^A-Za-z0-9_-]+'), '-');
      final dest = Directory('${root.path}/$stamp-$slug');
      await tmp.rename(dest.path);
      return BeatPackEntry(id: '$stamp-$slug', dir: dest.path, manifest: man);
    } on FormatException {
      if (await tmp.exists()) await tmp.delete(recursive: true);
      rethrow;
    } catch (e) {
      if (await tmp.exists()) await tmp.delete(recursive: true);
      throw FormatException('Balíček nejde rozbalit: $e');
    }
  }

  Future<void> delete(BeatPackEntry e) async {
    final d = Directory(e.dir);
    if (await d.exists()) await d.delete(recursive: true);
  }
}
