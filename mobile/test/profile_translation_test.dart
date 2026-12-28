import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/testing.dart';
import 'package:http/http.dart' as http;
import 'package:vitae_mobile/data/live_api.dart';

import 'live_screen_regeneration_test.dart' show liveApp, server;

class TranslationTestFixture {
  var translate = true;
  var loseFirstResponse = false;
  var status = 'QUEUED';
  final commands = <http.Request>[];
  var statusReads = 0;

  LiveApi api(String host) => LiveApi(
    host,
    client: MockClient((request) async {
      final segments = request.url.pathSegments;
      switch (segments.last) {
        case 'session':
          return reply({
            'capabilities': {
              'profiles.manage.read': true,
              'profiles.manage.change': true,
              'profiles.manage.delete': false,
              if (translate) ...{
                'profiles.manage.translate': true,
                'profiles.manage.translation_status': true,
              },
            },
          });
        case 'profiles':
          return reply({
            'items': [
              {'id': 'p1', 'name': 'Backend'},
              {'id': 'p3', 'name': 'Español'},
            ],
          });
        case 'applications':
          return reply({'items': [], 'nextCursor': null});
        case 'manage':
          expect(request.url.queryParameters, {'profileId': 'p1'});
          if (request.method == 'GET') {
            return reply({
              'profileId': 'p1',
              'name': 'Backend',
              'revision': '1' * 64,
              'applications': 0,
              'searches': 0,
              'canDelete': true,
              'fallbackName': '',
            });
          }
          expect(request.method, 'POST');
          final body = jsonDecode(request.body) as Json;
          expect(body['action'], 'TRANSLATE');
          expect(body['language'], 'Spanish');
          commands.add(request);
          if (loseFirstResponse && commands.length == 1) {
            throw http.ClientException('Lost acknowledgement');
          }
          return reply({'profileId': 'p3', 'status': 'QUEUED'}, 202);
        case 'p3':
          expect(
            request.url.path,
            '/api/mobile/v1/profiles/p1/translations/p3',
          );
          statusReads++;
          return reply({'profileId': 'p3', 'status': status});
        default:
          throw StateError('Unexpected request: ${request.url}');
      }
    }),
  );
}

Future<http.Response> reply(Object body, [int status = 200]) async =>
    http.Response.bytes(
      utf8.encode(jsonEncode(body)),
      status,
      headers: {'Content-Type': 'application/json; charset=utf-8'},
    );

Future<TranslationTestFixture> open(
  WidgetTester tester, [
  TranslationTestFixture? fixture,
  PendingProfileTranslation? pending,
]) async {
  final f = fixture ?? TranslationTestFixture();
  addTearDown(() => tester.binding.setSurfaceSize(null));
  await tester.binding.setSurfaceSize(const Size(360, 780));
  FlutterSecureStorage.setMockInitialValues({
    'dossier.device.v1': jsonEncode({
      'origin': server,
      'token': 'token',
      'deviceId': 'phone',
    }),
  });
  addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
  if (pending != null) {
    await Device(
      Uri.parse(server),
      'token',
      deviceId: 'phone',
    ).rememberPendingTranslation(pending);
  }
  await tester.pumpWidget(liveApp(f.api));
  await tester.pumpAndSettle();
  await tester.tap(find.byTooltip('Profile sections'));
  await tester.pumpAndSettle();
  await tester.tap(find.text('Manage profiles'));
  await tester.pumpAndSettle();
  return f;
}

Future<void> tap(WidgetTester tester, Finder target) async {
  await tester.ensureVisible(target.last);
  await tester.pumpAndSettle();
  await tester.tap(target.last);
  await tester.pumpAndSettle();
}

Future<void> start(WidgetTester tester) async {
  await tap(tester, find.text('Translate profile'));
  await tester.enterText(
    find.byKey(const ValueKey('profile-dialog-name')),
    'Español',
  );
  await tester.enterText(
    find.byKey(const ValueKey('profile-dialog-language')),
    'Spanish',
  );
  await tap(tester, find.byKey(const ValueKey('profile-dialog-confirm')));
}

void main() {
  testWidgets(
    'lost translation acknowledgement survives restart without automatic dispatch',
    (tester) async {
      final fixture = await open(
        tester,
        TranslationTestFixture()..loseFirstResponse = true,
      );
      await start(tester);
      expect(find.text('Retry same request'), findsOneWidget);
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pumpAndSettle();
      await tester.pumpWidget(liveApp(fixture.api));
      await tester.pumpAndSettle();
      await tap(tester, find.byTooltip('Profile sections'));
      await tap(tester, find.text('Manage profiles'));
      expect(fixture.commands, hasLength(1));
      expect(find.text('Retry same request'), findsOneWidget);
      await tap(tester, find.text('Retry same request'));
      expect(fixture.commands, hasLength(2));
      expect(fixture.commands.last.body, fixture.commands.first.body);
      expect(
        fixture.commands.last.headers['Idempotency-Key'],
        fixture.commands.first.headers['Idempotency-Key'],
      );
      expect(find.text('Retry same request'), findsNothing);
      expect(
        find.byKey(const ValueKey('profile-translation-check')),
        findsOneWidget,
      );
    },
  );

  testWidgets(
    'accepted translation permits an explicit status check then selection',
    (tester) async {
      final fixture = await open(tester);
      await start(tester);
      expect(fixture.commands, hasLength(1));
      expect(jsonDecode(fixture.commands.single.body), {
        'action': 'TRANSLATE',
        'name': 'Español',
        'language': 'Spanish',
        'revision': '1' * 64,
      });
      expect(
        find.byKey(const ValueKey('profile-translation-continue')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('profile-translation-check')),
        findsOneWidget,
      );
      fixture.status = 'DONE';
      await tap(
        tester,
        find.byKey(const ValueKey('profile-translation-check')),
      );
      expect(fixture.statusReads, 1);
      await tap(
        tester,
        find.byKey(const ValueKey('profile-translation-continue')),
      );
      expect(find.text('Manage profiles'), findsNothing);
      expect(
        await Device(
          Uri.parse(server),
          'token',
          deviceId: 'phone',
        ).selectedProfile(),
        'p3',
      );
    },
  );

  testWidgets('older capabilities hide translation start', (tester) async {
    await open(tester, TranslationTestFixture()..translate = false);
    expect(find.text('Translate profile'), findsNothing);
  });

  testWidgets('language is required before action starts', (tester) async {
    final fixture = await open(tester);
    await tap(tester, find.text('Translate profile'));
    await tester.enterText(
      find.byKey(const ValueKey('profile-dialog-name')),
      'Name',
    );
    await tester.enterText(
      find.byKey(const ValueKey('profile-dialog-language')),
      '',
    );
    await tap(tester, find.byKey(const ValueKey('profile-dialog-confirm')));
    expect(fixture.commands, isEmpty);
  });

  testWidgets('restored marker checks status but never auto-replays', (
    tester,
  ) async {
    FlutterSecureStorage.setMockInitialValues({
      'dossier.device.v1': jsonEncode({
        'origin': server,
        'token': 'token',
        'deviceId': 'phone',
      }),
      'dossier.translation.pending.v1': jsonEncode({
        'source': 'p1',
        'copy': 'p3',
        'language': 'Spanish',
        'deviceId': 'phone',
        'origin': server,
      }),
    });
    final fixture = await open(tester, null, (
      source: 'p1',
      copy: 'p3',
      language: 'Spanish',
    ));
    expect(fixture.commands, isEmpty);
    expect(fixture.statusReads, 0);
    expect(
      find.byKey(const ValueKey('profile-translation-check')),
      findsOneWidget,
    );
    fixture.status = 'DONE';
    await tap(tester, find.byKey(const ValueKey('profile-translation-check')));
    expect(fixture.statusReads, 1);
    expect(fixture.commands, isEmpty);
    await tap(
      tester,
      find.byKey(const ValueKey('profile-translation-continue')),
    );
    expect(
      await Device(
        Uri.parse(server),
        'token',
        deviceId: 'phone',
      ).pendingProfileTranslation('p1'),
      isNull,
    );
  });
}
