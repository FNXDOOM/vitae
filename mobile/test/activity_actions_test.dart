import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/live_activity.dart';

const _origin = 'https://dossier.example';
const _profile = 'profile';
const _app = 'app';
const _activityRevision = '2026-12-25T01:02:03Z';
const _roundRevision = '2026-12-24T09:10:11.012Z';
const _noteRevision = '2026-12-24T10:11:12.999Z';
const _created = '2026-12-24T10:11:12.123456789+02:30';

Map<String, dynamic> _round({bool includePrep = true, bool done = false}) => {
  'id': 'round-1',
  'revision': _roundRevision,
  'round': 1,
  'at': null,
  'minutes': null,
  'place': 'Remote',
  'people': '',
  'text': 'Initial round notes',
  if (includePrep)
    'prep': [
      {
        'text': 'Review the portfolio',
        'why': 'The panel will ask about recent work.',
        'done': done,
        'doneAt': done ? '2026-12-25T01:02:03.123456789-04:00' : null,
      },
    ],
};

Map<String, dynamic> _note() => {
  'id': 'note-1',
  'revision': _noteRevision,
  'created': _created,
  'text': 'Ask about team structure.',
};

Map<String, dynamic> _activity({
  bool includePrep = true,
  bool prepDone = false,
  bool includeNote = true,
}) => {
  'profileId': _profile,
  'applicationId': _app,
  'revision': _activityRevision,
  'notes': [if (includeNote) _note()],
  'rounds': [_round(includePrep: includePrep, done: prepDone)],
  'events': [],
  'skillRoles': [],
};

http.Response _json(Map<String, dynamic> body) =>
    http.Response(jsonEncode(body), 200);

LiveActivity _screen(
  LiveApi api, {
  bool canChange = true,
  bool canDeleteNote = false,
  bool canTickPrep = false,
}) => LiveActivity(
  api: api,
  device: Device(Uri.parse(_origin), 'device-token'),
  profile: _profile,
  app: _app,
  canChange: canChange,
  canDeleteNote: canDeleteNote,
  canTickPrep: canTickPrep,
);

Future<void> _show(
  WidgetTester tester,
  LiveApi api, {
  bool canChange = true,
  bool canDeleteNote = false,
  bool canTickPrep = false,
}) async {
  await tester.pumpWidget(
    MaterialApp(
      home: _screen(
        api,
        canChange: canChange,
        canDeleteNote: canDeleteNote,
        canTickPrep: canTickPrep,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets(
    'requirements recovery keeps the original key across restart and read-only access',
    (tester) async {
      FlutterSecureStorage.setMockInitialValues({});
      addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
      var posts = 0, gets = 0;
      String? key;
      final api = LiveApi(
        _origin,
        client: MockClient((r) async {
          if (r.url.path.endsWith('/activity')) {
            return _json({
              ..._activity(),
              'requirementsCheck': 'READY',
              'match': [
                {
                  'requirement': 'Design tools',
                  'result': gets >= 2 ? 'covered' : 'gap',
                },
              ],
            });
          }
          expect(r.url.path.endsWith('/requirements-check'), isTrue);
          if (r.method == 'POST') {
            posts++;
            key = r.headers['Idempotency-Key'];
            expect(jsonDecode(r.body), {
              'expectedApplicationRevision': _activityRevision,
              'confirm': true,
            });
            throw http.ClientException('lost');
          }
          expect(r.method, 'GET');
          expect(r.headers['Idempotency-Key'], key);
          gets++;
          if (gets == 1) return http.Response('', 404);
          return _json({'jobId': 'job_req_test', 'status': 'DONE'});
        }),
      );
      addTearDown(api.close);
      Future<void> open(bool writable) async {
        await tester.pumpWidget(const SizedBox.shrink());
        await tester.pumpWidget(
          MaterialApp(
            home: LiveActivity(
              api: api,
              device: Device(Uri.parse(_origin), 'token', deviceId: 'one'),
              profile: _profile,
              app: _app,
              canChange: writable,
              checkRequirements: writable,
              requirementsStatus: true,
              prepareStatus: true,
              prepare: writable,
            ),
          ),
        );
        await tester.pumpAndSettle();
      }

      Future<void> press(String label) async {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      await open(true);
      await press('Check again');
      await press('Cancel');
      expect(posts, 0);
      await press('Check again');
      await press('Run check');
      expect(find.text('Prepare for interview'), findsNothing);
      await open(false);
      await press('Find requirements request');
      expect(find.text('0 of 1 requirements covered'), findsOneWidget);
      await press('Find requirements request');
      expect(find.text('1 of 1 requirements covered'), findsOneWidget);
      expect(posts, 1);
      expect(gets, 2);
    },
  );
  testWidgets(
    'lost preparation survives reopening and uses only its original key',
    (tester) async {
      FlutterSecureStorage.setMockInitialValues({});
      addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
      var posts = 0, lookups = 0;
      String? key;
      final api = LiveApi(
        _origin,
        client: MockClient((r) async {
          if (!r.url.path.endsWith('/interview-preparation')) {
            return _json(_activity(includePrep: lookups >= 3));
          }
          expect(r.url.queryParameters, {'profileId': _profile});
          if (r.method == 'POST') {
            posts++;
            key = r.headers['Idempotency-Key'];
            expect(key, isNotEmpty);
            expect(jsonDecode(r.body), {
              'expectedApplicationRevision': _activityRevision,
              'confirm': true,
              'round': {'id': 'round-1', 'revision': _roundRevision},
            });
            throw http.ClientException('lost acknowledgement');
          }
          expect(r.method, 'GET');
          expect(r.body, isEmpty);
          expect(r.headers['Idempotency-Key'], key);
          lookups++;
          if (lookups == 1) return http.Response('', 404);
          return _json({
            'jobId': 'job_prep_test',
            'status': lookups == 2 ? 'RUNNING' : 'DONE',
          });
        }),
      );
      addTearDown(api.close);
      Future<void> open(String id, {bool writable = true}) async {
        await tester.pumpWidget(const SizedBox.shrink());
        await tester.pumpWidget(
          MaterialApp(
            home: LiveActivity(
              api: api,
              device: Device(Uri.parse(_origin), 'device-token', deviceId: id),
              profile: _profile,
              app: _app,
              prepareStatus: true,
              canChange: writable,
              prepare: writable,
              canTickPrep: writable,
            ),
          ),
        );
        await tester.pumpAndSettle();
      }

      Future<void> tap(String label) async {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      await open('original');
      await tap('Prepare for interview');
      await tap('Cancel');
      expect(posts, 0);
      await tap('Prepare for interview');
      await tap('Create checklist');
      expect(find.text('Find checklist request'), findsOneWidget);
      await open('other');
      expect(find.text('Find checklist request'), findsNothing);
      await open('original', writable: false);
      await tap('Find checklist request');
      await tap('Find checklist request');
      await tap('Check checklist status');
      expect(find.text('Prepare for interview'), findsNothing);
      expect(find.text('Review the portfolio'), findsOneWidget);
      expect(posts, 1);
      expect(lookups, 3);
    },
  );
  testWidgets('older activity is separate from the first round action', (
    tester,
  ) async {
    final cursor = '50.${'a' * 64}';
    final api = LiveApi(
      _origin,
      client: MockClient((r) async {
        final older = r.url.queryParameters['historyAfter'];
        if (older != null) expect(older, cursor);
        return _json({
          ..._activity(includeNote: older != null),
          'rounds': [],
          if (older == null) ...{'historyAfter': cursor, 'nextRound': 1},
        });
      }),
    );
    addTearDown(api.close);
    await _show(tester, api);
    expect(find.text('Add the first round'), findsOneWidget);
    await tester.tap(find.text('Older activity'));
    await tester.pumpAndSettle();
    expect(find.text('Add the first round'), findsNothing);
    expect(find.text('Newer activity'), findsOneWidget);
    expect(find.text('Edit note'), findsOneWidget);
  });
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('ticking prep posts the scoped item and reloads its state', (
    tester,
  ) async {
    var prepDone = false;
    var gets = 0;
    final posts = <http.Request>[];
    final api = LiveApi(
      _origin,
      client: MockClient((request) async {
        if (request.method == 'GET') {
          gets++;
          return _json(_activity(prepDone: prepDone));
        }
        posts.add(request);
        prepDone = true;
        return http.Response('', 204);
      }),
    );
    addTearDown(api.close);

    await _show(tester, api, canTickPrep: true);
    await tester.tap(find.byKey(const ValueKey('prep-round-1-0')));
    await tester.pumpAndSettle();

    expect(gets, 2);
    expect(posts, hasLength(1));
    final request = posts.single;
    expect(request.method, 'POST');
    expect(request.url.path, '/api/mobile/v1/applications/app/activity');
    expect(request.url.queryParameters, {'profileId': _profile});
    expect(request.headers['authorization'], 'Bearer device-token');
    expect(request.headers['idempotency-key'], isNotEmpty);
    expect(jsonDecode(request.body), {
      'kind': 'TICK_PREP',
      'revision': _activityRevision,
      'id': 'round-1',
      'itemRevision': _roundRevision,
      'index': 0,
      'done': true,
    });
    expect(
      tester
          .widget<CheckboxListTile>(
            find.byKey(const ValueKey('prep-round-1-0')),
          )
          .value,
      isTrue,
    );
    expect(find.textContaining('Completed '), findsOneWidget);
  });

  testWidgets('prep is view-only unless both change and tick are allowed', (
    tester,
  ) async {
    var posts = 0;
    final api = LiveApi(
      _origin,
      client: MockClient((request) async {
        if (request.method == 'POST') posts++;
        return _json(_activity());
      }),
    );
    addTearDown(api.close);

    for (final permissions in [
      (canChange: true, canTickPrep: false),
      (canChange: false, canTickPrep: true),
    ]) {
      await _show(
        tester,
        api,
        canChange: permissions.canChange,
        canTickPrep: permissions.canTickPrep,
      );
      final finder = find.byKey(const ValueKey('prep-round-1-0'));
      expect(tester.widget<CheckboxListTile>(finder).onChanged, isNull);
      await tester.tap(finder);
      await tester.pumpAndSettle();
      expect(posts, 0);
    }
  });

  testWidgets('prep stays disabled while its request is pending', (
    tester,
  ) async {
    final response = Completer<http.Response>();
    var posts = 0;
    final api = LiveApi(
      _origin,
      client: MockClient((request) async {
        if (request.method == 'POST') {
          posts++;
          return response.future;
        }
        return _json(_activity());
      }),
    );
    addTearDown(api.close);

    await _show(tester, api, canTickPrep: true);
    final checkbox = find.byKey(const ValueKey('prep-round-1-0'));
    await tester.tap(checkbox);
    await tester.pump();

    expect(posts, 1);
    expect(tester.widget<CheckboxListTile>(checkbox).onChanged, isNull);
    expect(find.byType(LinearProgressIndicator), findsOneWidget);

    response.complete(http.Response('', 204));
    await tester.pumpAndSettle();
    expect(posts, 1);
  });

  testWidgets('a conflict blocks edits until Reload activity is used', (
    tester,
  ) async {
    var posts = 0;
    var gets = 0;
    final api = LiveApi(
      _origin,
      client: MockClient((request) async {
        if (request.method == 'POST') {
          posts++;
          return http.Response('{}', 409);
        }
        gets++;
        return _json(_activity());
      }),
    );
    addTearDown(api.close);

    await _show(tester, api, canTickPrep: true);
    final checkbox = find.byKey(const ValueKey('prep-round-1-0'));
    await tester.tap(checkbox);
    await tester.pumpAndSettle();

    expect(posts, 1);
    expect(gets, 1);
    expect(find.text('Reload activity'), findsOneWidget);
    expect(tester.widget<CheckboxListTile>(checkbox).onChanged, isNull);

    await tester.tap(find.text('Reload activity'));
    await tester.pumpAndSettle();

    expect(gets, 2);
    expect(find.text('Reload activity'), findsNothing);
    expect(tester.widget<CheckboxListTile>(checkbox).onChanged, isNotNull);
  });

  testWidgets(
    'delete confirmation reloads and Undo restores the original note payload',
    (tester) async {
      var noteExists = true;
      final posts = <http.Request>[];
      final api = LiveApi(
        _origin,
        client: MockClient((request) async {
          if (request.method == 'GET') {
            return _json(_activity(includeNote: noteExists));
          }
          posts.add(request);
          final body = jsonDecode(request.body) as Map<String, dynamic>;
          noteExists = body['kind'] == 'RESTORE_NOTE';
          return http.Response('', 204);
        }),
      );
      addTearDown(api.close);

      await _show(tester, api, canDeleteNote: true);
      await tester.tap(find.text('Remove note'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(FilledButton, 'Delete note'));
      await tester.pumpAndSettle();

      expect(find.text('Private note deleted.'), findsOneWidget);
      expect(find.text('Undo'), findsOneWidget);
      expect(posts, hasLength(1));
      final deletion = posts.single;
      final deletedBody = {
        'kind': 'DELETE_NOTE',
        'revision': _activityRevision,
        'id': 'note-1',
        'itemRevision': _noteRevision,
        'text': 'Ask about team structure.',
        'created': _created,
      };
      expect(jsonDecode(deletion.body), deletedBody);
      final deletionKey = deletion.headers['idempotency-key'];
      expect(deletionKey, isNotEmpty);

      await tester.tap(find.text('Undo'));
      await tester.pumpAndSettle();

      expect(posts, hasLength(2));
      expect(jsonDecode(posts.last.body), {
        ...deletedBody,
        'kind': 'RESTORE_NOTE',
      });
      expect(posts.last.headers['idempotency-key'], deletionKey);
      expect(find.text('Private note deleted.'), findsNothing);
      expect(find.text('Ask about team structure.'), findsOneWidget);
    },
  );

  testWidgets('lost delete and undo replies keep the original request key', (
    tester,
  ) async {
    final posts = <http.Request>[];
    var exists = true;
    final api = LiveApi(
      _origin,
      client: MockClient((request) async {
        if (request.method == 'GET') {
          return _json(_activity(includeNote: exists));
        }
        posts.add(request);
        exists = jsonDecode(request.body)['kind'] == 'RESTORE_NOTE';
        return http.Response('', posts.length < 3 ? 502 : 204);
      }),
    );
    addTearDown(api.close);
    await _show(tester, api, canDeleteNote: true);
    await tester.tap(find.text('Remove note'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Delete note'));
    await tester.pumpAndSettle();
    expect(posts, hasLength(1));
    await tester.tap(find.text('Reload activity'));
    await tester.pumpAndSettle();
    expect(posts, hasLength(1));
    await tester.tap(find.text('Undo'));
    await tester.pumpAndSettle();
    expect(posts, hasLength(2));
    await tester.tap(find.text('Undo'));
    await tester.pumpAndSettle();
    expect(posts, hasLength(3));
    expect(
      posts.map((r) => r.headers['idempotency-key']).toSet(),
      hasLength(1),
    );
    expect(posts.last.body, posts[1].body);
    expect(find.text('Ask about team structure.'), findsOneWidget);
    expect(find.text('Undo'), findsNothing);
  });

  testWidgets('note removal requires both change and delete permission', (
    tester,
  ) async {
    final api = LiveApi(
      _origin,
      client: MockClient((_) async => _json(_activity())),
    );
    addTearDown(api.close);

    for (final permissions in [
      (canChange: true, canDeleteNote: false),
      (canChange: false, canDeleteNote: true),
    ]) {
      await _show(
        tester,
        api,
        canChange: permissions.canChange,
        canDeleteNote: permissions.canDeleteNote,
      );
      expect(find.text('Remove note'), findsNothing);
    }
  });

  testWidgets('older activity responses without prep remain viewable', (
    tester,
  ) async {
    final api = LiveApi(
      _origin,
      client: MockClient((_) async => _json(_activity(includePrep: false))),
    );
    addTearDown(api.close);

    await _show(tester, api, canTickPrep: true);

    expect(find.text('Initial round notes'), findsOneWidget);
    expect(find.byKey(const ValueKey('prep-round-1-0')), findsNothing);
  });
}
