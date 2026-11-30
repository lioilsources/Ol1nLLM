import 'dart:convert';
import 'dart:io';

import 'package:archive/archive_io.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:ol1n_llm/models/beat_pack.dart';
import 'package:ol1n_llm/services/beat_pack_store.dart';

Map<String, dynamic> _manifest({
  int slides = 3,
  String format = kBeatPackFormat,
}) => {
  'format': format,
  'version': 1,
  'name': 'stroboskop test',
  'width': 72,
  'height': 128,
  'bpm': 126.0,
  'parts': [
    {'name': 'a-01', 'from': 0, 'to': 2},
    {'name': 'a-02', 'from': 2, 'to': slides},
  ],
  'slides': [
    for (var i = 0; i < slides; i++)
      {
        'file': 'slides/${(i + 1).toString().padLeft(5, '0')}.jpg',
        'beats': i == 1 ? 0.5 : 1,
        'title': 's$i',
      },
  ],
};

String _zip(
  Directory dir,
  Map<String, dynamic> manifest, {
  bool dropSlide = false,
}) {
  final a = Archive();
  final mj = utf8.encode(jsonEncode(manifest));
  a.add(ArchiveFile('manifest.json', mj.length, mj));
  final slides = (manifest['slides'] as List).cast<Map<String, dynamic>>();
  for (var i = 0; i < slides.length; i++) {
    if (dropSlide && i == 1) continue;
    a.add(ArchiveFile(slides[i]['file'] as String, 3, [1, 2, 3]));
  }
  final path = '${dir.path}/t.beatpack';
  File(path).writeAsBytesSync(ZipEncoder().encode(a));
  return path;
}

void main() {
  group('BeatSchedule', () {
    final m = BeatPackManifest.fromJson(_manifest(slides: 4));

    test('lays slides on beats and loops', () {
      final s = BeatSchedule(m.slides, from: 0, to: 4); // 1, 0.5, 1, 1
      expect(s.length, 3.5);
      expect(s.at(0).index, 0);
      expect(s.at(0.99).index, 0);
      expect(s.at(1.0).index, 1);
      expect(s.at(1.25).phase, closeTo(0.5, 1e-9));
      expect(s.at(1.5).index, 2);
      expect(s.at(3.4).index, 3);
      expect(s.at(3.5).index, 0); // loop
      expect(s.at(-0.5).index, 3);
    });

    test('a part indexes into the whole pack', () {
      final s = BeatSchedule(m.slides, from: 2, to: 4);
      expect(s.at(0).index, 2);
      expect(s.at(1).index, 3);
      expect(s.at(2).index, 2);
    });
  });

  test('manifest rejects other files', () {
    expect(
      () => BeatPackManifest.fromJson(_manifest(format: 'x')),
      throwsFormatException,
    );
  });

  group('BeatPackStore', () {
    late Directory tmp;
    late BeatPackStore store;
    setUp(() {
      tmp = Directory.systemTemp.createTempSync('beatpack');
      store = BeatPackStore(root: () async => Directory('${tmp.path}/packs'));
    });
    tearDown(() => tmp.deleteSync(recursive: true));

    test('imports, lists and deletes', () async {
      final e = await store.import(_zip(tmp, _manifest()));
      expect(e.manifest.slides.length, 3);
      expect(File(e.slidePath(2)).existsSync(), isTrue);
      final list = await store.list();
      expect(list.map((x) => x.id), [e.id]);
      expect(list.single.manifest.bpm, 126);
      await store.delete(e);
      expect(await store.list(), isEmpty);
    });

    test('an incomplete pack leaves nothing behind', () async {
      await expectLater(
        store.import(_zip(tmp, _manifest(), dropSlide: true)),
        throwsA(isA<FormatException>()),
      );
      expect(Directory('${tmp.path}/packs').listSync(), isEmpty);
    });

    test('a file that is not a zip is a readable error', () async {
      final p = '${tmp.path}/x.beatpack';
      File(p).writeAsStringSync('nope');
      await expectLater(store.import(p), throwsA(isA<FormatException>()));
    });
  });
}
