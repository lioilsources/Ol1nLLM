import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ol1n_llm/models/gen_node.dart';
import 'package:ol1n_llm/models/video_scene.dart';
import 'package:ol1n_llm/providers/image_studio_provider.dart';
import 'package:ol1n_llm/screens/drive_trim_screen.dart';
import 'package:ol1n_llm/screens/image_studio_screen.dart'
    show animateSheetForTesting, kDriveVideoExtensions;
import 'package:ol1n_llm/services/image_backend.dart';
import 'package:ol1n_llm/services/video_service.dart';

/// „Podle videa" (motion from the user's own clip): catalog, node, upload,
/// retry after the server dropped the clip, the sheet. Fixtures are real
/// responses of video-stack serve.py.
void main() {
  final catalogJson = File('test/fixtures/video_scenes_drive.json').readAsStringSync();
  const spec = VideoDriveSpec();

  setUp(() => VideoService.pollInterval = Duration.zero);

  group('catalog', () {
    test('drive limits parse from the real catalog', () async {
      final svc = VideoService(
        client: MockClient((_) async => http.Response.bytes(utf8.encode(catalogJson), 200)),
        headers: const {},
      );
      final c = await svc.fetchCatalog();
      expect(c.scenes, isNotEmpty);
      expect(c.drive, isNotNull);
      expect(c.drive!.maxSeconds, 10);
      expect(c.drive!.maxUploadMb, lessThan(100));
      expect(c.drive!.audio, isTrue);
    });

    test('an older server without drive hides the option', () async {
      final legacy = jsonDecode(catalogJson) as Map<String, dynamic>..remove('drive');
      final svc = VideoService(
        client: MockClient((_) async => http.Response.bytes(utf8.encode(jsonEncode(legacy)), 200)),
        headers: const {},
      );
      expect((await svc.fetchCatalog()).drive, isNull);
    });

    test('estimate grows with the section', () {
      expect(spec.minutesFor(2), lessThan(spec.minutesFor(10)));
    });
  });

  group('GenNode', () {
    test('drive fields survive JSON and copyWith', () {
      final n = GenNode.create(
        prompt: 'Podle videa',
        isVideo: true,
        driveId: 'a' * 64,
        driveStart: 1.5,
        driveSeconds: 8,
        driveAudio: true,
      ).copyWith(driveFileName: '${'a' * 64}.mov');
      final back = GenNode.fromJson(jsonDecode(jsonEncode(n.toJson())) as Map<String, dynamic>);
      expect(back.isDrive, isTrue);
      expect(back.driveFileName, '${'a' * 64}.mov');
      expect((back.driveStart, back.driveSeconds, back.driveAudio), (1.5, 8.0, true));
      expect(back.copyWith(status: GenStatus.ready).driveId, 'a' * 64);
    });

    test('an old record without drive fields loads unchanged', () {
      final old = GenNode.create(prompt: 'wink', isVideo: true, sceneId: 'wink').toJson();
      expect(old.keys.where((k) => k.startsWith('drive')), isEmpty);
      final back = GenNode.fromJson(old);
      expect(back.isDrive, isFalse);
      expect(back.driveAudio, isFalse);
      expect(back.sceneId, 'wink');
    });
  });

  group('state', () {
    test('copyWith keeps the drive limits', () {
      const s = ImageStudioState(videoDrive: spec);
      expect(s.copyWith(currentNodeId: 'x').videoDrive, isNotNull);
    });

    test('every rebuild site carries them next to videoCustom', () {
      // Stejná past jako „Rozhýbat" v 1.12.0 (viz figure_test.dart).
      final src = File('lib/providers/image_studio_provider.dart').readAsStringSync();
      final custom = RegExp(r'videoCustom: state\.videoCustom,').allMatches(src).length;
      final both = RegExp(
        r'videoCustom: state\.videoCustom,\s*videoDrive: state\.videoDrive,',
      ).allMatches(src).length;
      expect(custom, greaterThan(0));
      expect(both, custom);
    });
  });

  group('upload and job', () {
    late Directory tmp;
    late File clip;
    late String sha;
    setUp(() async {
      tmp = Directory.systemTemp.createTempSync('drive');
      clip = File('${tmp.path}/clip.mov')..writeAsBytesSync(List.generate(300000, (i) => i % 251));
      sha = await VideoService.fileSha256(clip);
    });
    tearDown(() => tmp.deleteSync(recursive: true));

    test('sha256 is the hex digest of the content', () {
      expect(sha, hasLength(64));
      expect(RegExp(r'^[0-9a-f]+$').hasMatch(sha), isTrue);
    });

    test('a clip the server dropped is uploaded again, then the job runs', () async {
      final calls = <String>[];
      var posts = 0;
      Uint8List? putBody;
      final svc = VideoService(
        headers: const {'Content-Type': 'application/json'},
        client: MockClient((req) async {
          calls.add('${req.method} ${req.url.path.replaceAll(sha, '<sha>')}');
          switch ((req.method, req.url.path)) {
            case ('HEAD', _):
              return http.Response('', 200); // the server still says yes…
            case ('POST', '/v1/video/jobs'):
              final body = jsonDecode(req.body) as Map<String, dynamic>;
              expect(body['drive'], sha);
              expect(body['start'], 1.5);
              expect(body['audio'], isTrue);
              // …but the TTL sweep took it before the job came
              if (posts++ == 0) return http.Response('{"error": "video is gone"}', 404);
              return http.Response('{"job_id": "2f876dd5", "beats": 2}', 202);
            case ('PUT', _):
              putBody = req.bodyBytes;
              return http.Response(
                '{"seconds": 7.0, "fps": 60.0, "width": 766, "height": 688, "audio": true, "id": "$sha"}',
                201,
              );
            default:
              return http.Response.bytes(
                utf8.encode(
                  '{"id": "2f876dd5", "kind": "drive", "scene": "drive", "status": "error", "beat": 0, '
                  '"beats": 2, "phase": "pose", "error": "Ve videu není dost dobře vidět postava"}',
                ),
                200,
              );
          }
        }),
      );
      final events = await svc
          .animateDrive(
            image: Uint8List.fromList([1, 2, 3]),
            video: clip,
            sha: sha,
            start: 1.5,
            seconds: 6,
            audio: true,
            seed: 7,
          )
          .toList();
      expect(calls, [
        'HEAD /v1/video/drives/<sha>',
        'POST /v1/video/jobs',
        'PUT /v1/video/drives/<sha>',
        'POST /v1/video/jobs',
        'GET /v1/video/jobs/2f876dd5',
      ]);
      expect(putBody, clip.readAsBytesSync());
      expect(events.whereType<GenUploading>().last.fraction, 1.0);
      expect(events.whereType<GenSubmitted>().single.jobId, '2f876dd5');
      expect((events.last as GenFailed).message, contains('postava'));
    });

    test('a refused upload ends with the server message and no job', () async {
      final calls = <String>[];
      final svc = VideoService(
        headers: const {},
        client: MockClient((req) async {
          calls.add(req.method);
          if (req.method == 'HEAD') return http.Response('', 404);
          return http.Response.bytes(utf8.encode('{"error": "video má 120 MB, limit je 90 MB"}'), 413);
        }),
      );
      final events = await svc
          .animateDrive(
            image: Uint8List(1),
            video: clip,
            sha: sha,
            start: 0,
            seconds: 5,
            audio: false,
            seed: 1,
          )
          .toList();
      expect(calls, ['HEAD', 'PUT']);
      expect((events.last as GenFailed).message, contains('90 MB'));
    });

    test('the pose phase reports indeterminate progress', () async {
      var n = 0;
      final svc = VideoService(
        headers: const {},
        client: MockClient((_) async => http.Response(
              n++ == 0
                  ? '{"id": "2f876dd5", "kind": "drive", "status": "running", "beat": 0, "beats": 2, '
                        '"phase": "pose", "error": null}'
                  : '{"id": "2f876dd5", "status": "error", "beats": 2, "error": "x"}',
              200,
            )),
      );
      final events = await svc.follow('2f876dd5').toList();
      final first = events.first as GenRunning;
      expect((first.step, first.total), (0, 0));
    });
  });

  group('section', () {
    test('default is from the start, as long as allowed', () {
      final s = defaultDriveSelection(30, spec)!;
      expect((s.start, s.seconds, s.audio), (0.0, 10.0, true));
      expect(defaultDriveSelection(6, spec)!.seconds, 6);
      expect(defaultDriveSelection(1.5, spec), isNull);
    });

    test('clamp keeps the start and shortens to what is left', () {
      final c = clampDriveSelection(
        const DriveSelection(start: 25, seconds: 10, audio: true),
        30,
        spec,
      );
      expect((c.start, c.seconds), (25.0, 5.0));
      final late = clampDriveSelection(
        const DriveSelection(start: 29.5, seconds: 10, audio: true),
        30,
        spec,
      );
      expect(late.start, 28);
      expect(late.seconds, 2);
    });
  });

  test('„Ze Souborů" lists the iPhone and Android clip types', () {
    // A custom type is what makes iOS open Files instead of the photo library.
    expect(kDriveVideoExtensions, containsAll(['mov', 'mp4']));
    expect(kDriveVideoExtensions.every((e) => e == e.toLowerCase() && !e.startsWith('.')), isTrue);
  });

  group('sheet', () {
    Future<void> pump(WidgetTester t, VideoDriveSpec? drive) => t.pumpWidget(
          MaterialApp(home: Scaffold(body: animateSheetForTesting(custom: const VideoCustomSpec(), drive: drive))),
        );

    testWidgets('offers „Podle videa" only when the server does', (t) async {
      await pump(t, null);
      expect(find.text('Podle videa'), findsNothing);
      await pump(t, spec);
      expect(find.text('Podle videa'), findsOneWidget);
      expect(find.text('Z Fotek'), findsOneWidget);
      expect(find.text('Ze Souborů'), findsOneWidget);
    });
  });
}
