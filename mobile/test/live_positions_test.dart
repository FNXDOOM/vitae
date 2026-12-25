import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/design/tokens.dart';
import 'package:vitae_mobile/features/live_screen.dart';

const server = 'https://dossier.example';

http.Response reply(Object body, [int status = 200]) =>
    http.Response.bytes(utf8.encode(jsonEncode(body)), status);

Widget liveApp(LiveApi Function(String server) apiFactory) {
  final controller = AppearanceController();
  final settings = controller.settings;
  const palette = DossierPalette.light();
  return MaterialApp(
    theme: buildDossierTheme(palette, settings),
    builder: (context, child) => DossierScope(
      palette: palette,
      settings: settings,
      controller: controller,
      child: child ?? const SizedBox.shrink(),
    ),
    home: LiveScreen(apiFactory: apiFactory),
  );
}

Map<String, dynamic> positionRow(String id) => {
  'id': id,
  'company': 'Studio',
  'title': id == 'job-1' ? 'Book editor' : 'Senior editor',
  'source': 'Board',
  'salary': '',
  'location': 'Berlin',
  'description': 'Books',
  'url': '',
  'complete': true,
  'remote': true,
  'score': null,
  'revision': '2026-12-19T12:00:00Z',
};

Future<void> openSavedPositions(
  WidgetTester tester, {
  required Future<http.Response> Function(http.Request) handle,
}) async {
  await tester.binding.setSurfaceSize(const Size(390, 844));
  addTearDown(() => tester.binding.setSurfaceSize(null));
  FlutterSecureStorage.setMockInitialValues({
    'dossier.device.v1': jsonEncode({
      'origin': server,
      'token': 'device-token',
    }),
  });
  addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));

  final client = MockClient(handle);
  await tester.pumpWidget(liveApp((_) => LiveApi(server, client: client)));
  await tester.pumpAndSettle();

  await tester.tap(find.text('Find').last);
  await tester.pumpAndSettle();
  await tester.tap(find.text('Saved').last);
  await tester.pumpAndSettle();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets(
    'read-only sessions cannot unsave, even if capability is present',
    (tester) async {
      var unsaveCalls = 0;
      await openSavedPositions(
        tester,
        handle: (request) async {
          switch (request.url.path) {
            case '/api/mobile/v1/session':
              return reply({
                'capabilities': {
                  'positions.read': true,
                  'positions.change': false,
                  'positions.unsave': true,
                },
              });
            case '/api/mobile/v1/profiles':
              return reply({
                'items': [
                  {'id': 'p1', 'name': 'Studio'},
                ],
              });
            case '/api/mobile/v1/applications':
              return reply({'items': [], 'nextCursor': null});
            case '/api/mobile/v1/positions':
              return reply({
                'items': request.url.queryParameters['saved'] == 'true'
                    ? [positionRow('job-1')]
                    : [],
                'nextCursor': null,
              });
            default:
              if (request.url.path.endsWith('/unsave')) unsaveCalls += 1;
              return reply({}, 404);
          }
        },
      );

      expect(find.text('Book editor'), findsOneWidget);
      expect(find.text('Unsave'), findsNothing);
      expect(find.text('Start application'), findsNothing);
      expect(unsaveCalls, 0);
    },
  );

  testWidgets('servers without positions.unsave hide the action', (
    tester,
  ) async {
    var unsaveCalls = 0;
    await openSavedPositions(
      tester,
      handle: (request) async {
        switch (request.url.path) {
          case '/api/mobile/v1/session':
            return reply({
              'capabilities': {
                'positions.read': true,
                'positions.change': true,
              },
            });
          case '/api/mobile/v1/profiles':
            return reply({
              'items': [
                {'id': 'p1', 'name': 'Studio'},
              ],
            });
          case '/api/mobile/v1/applications':
            return reply({'items': [], 'nextCursor': null});
          case '/api/mobile/v1/positions':
            return reply({
              'items': request.url.queryParameters['saved'] == 'true'
                  ? [positionRow('job-1')]
                  : [],
              'nextCursor': null,
            });
          default:
            if (request.url.path.endsWith('/unsave')) unsaveCalls += 1;
            return reply({}, 404);
        }
      },
    );

    expect(find.text('Book editor'), findsOneWidget);
    expect(find.text('Unsave'), findsNothing);
    expect(unsaveCalls, 0);
  });

  testWidgets('successful unsave removes the card and preserves pagination', (
    tester,
  ) async {
    var unsaveCalls = 0;
    var nextPageLoads = 0;
    await openSavedPositions(
      tester,
      handle: (request) async {
        switch (request.url.path) {
          case '/api/mobile/v1/session':
            return reply({
              'capabilities': {
                'positions.read': true,
                'positions.change': true,
                'positions.unsave': true,
              },
            });
          case '/api/mobile/v1/profiles':
            return reply({
              'items': [
                {'id': 'p1', 'name': 'Studio'},
              ],
            });
          case '/api/mobile/v1/applications':
            return reply({'items': [], 'nextCursor': null});
          case '/api/mobile/v1/positions':
            if (request.url.queryParameters['saved'] != 'true') {
              return reply({'items': [], 'nextCursor': null});
            }
            if (request.url.queryParameters['after'] == 'job-1') {
              nextPageLoads += 1;
              return reply({
                'items': [positionRow('job-2')],
                'nextCursor': null,
              });
            }
            return reply({
              'items': [positionRow('job-1')],
              'nextCursor': 'job-1',
            });
          case '/api/mobile/v1/positions/job-1/unsave':
            unsaveCalls += 1;
            expect(request.method, 'POST');
            expect(request.url.queryParameters, {'profileId': 'p1'});
            expect(jsonDecode(request.body), {
              'revision': '2026-12-19T12:00:00Z',
            });
            return http.Response('', 204);
          default:
            return reply({}, 404);
        }
      },
    );

    expect(find.text('Unsave'), findsOneWidget);
    await tester.tap(find.text('Unsave'));
    await tester.pumpAndSettle();

    expect(unsaveCalls, 1);
    expect(find.text('Book editor'), findsNothing);
    expect(find.text('No more saved positions'), findsOneWidget);
    expect(find.text('Next page'), findsOneWidget);

    await tester.tap(find.text('Next page'));
    await tester.pumpAndSettle();
    expect(nextPageLoads, 1);
    expect(find.text('Senior editor'), findsOneWidget);
  });

  testWidgets('a stale unsave conflict refreshes saved positions', (
    tester,
  ) async {
    var savedReads = 0;
    var unsaveCalls = 0;
    var positionWasRemovedElsewhere = false;
    await openSavedPositions(
      tester,
      handle: (request) async {
        switch (request.url.path) {
          case '/api/mobile/v1/session':
            return reply({
              'capabilities': {
                'positions.read': true,
                'positions.change': true,
                'positions.unsave': true,
              },
            });
          case '/api/mobile/v1/profiles':
            return reply({
              'items': [
                {'id': 'p1', 'name': 'Studio'},
              ],
            });
          case '/api/mobile/v1/applications':
            return reply({'items': [], 'nextCursor': null});
          case '/api/mobile/v1/positions':
            if (request.url.queryParameters['saved'] != 'true') {
              return reply({'items': [], 'nextCursor': null});
            }
            savedReads += 1;
            return reply({
              'items': positionWasRemovedElsewhere
                  ? []
                  : [positionRow('job-1')],
              'nextCursor': null,
            });
          case '/api/mobile/v1/positions/job-1/unsave':
            unsaveCalls += 1;
            positionWasRemovedElsewhere = true;
            return reply({}, 409);
          default:
            return reply({}, 404);
        }
      },
    );

    await tester.tap(find.text('Unsave'));
    await tester.pumpAndSettle();

    expect(unsaveCalls, 1);
    expect(savedReads, 2);
    expect(find.text('Book editor'), findsNothing);
    expect(find.text('No more saved positions'), findsOneWidget);
    expect(find.textContaining('Another edit was saved first'), findsOneWidget);
  });
}
