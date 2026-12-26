import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/asked_skills.dart';

const server = 'https://vitae.example';
Json view({
  int version = 1,
  bool hidden = false,
  bool skipped = false,
  bool covered = false,
  int postings = 5,
}) => {
  'profileId': 'p1',
  'revision': '$version' * 64,
  'postings': postings,
  'items': [
    if (!hidden && postings >= 5)
      {
        'key': 'kubernetes',
        'name': 'Kubernetes',
        'count': 4,
        'companies': ['Press', 'Studio'],
        'covered': covered,
      },
  ],
  'roles': [
    {
      'id': 'r1',
      'label': 'Editor · Press',
      'promptKey': skipped || covered || hidden || postings < 5
          ? ''
          : 'kubernetes',
    },
  ],
};

http.Response reply(Json data) =>
    http.Response.bytes(utf8.encode(jsonEncode(data)), 200);
Future<void> open(
  WidgetTester tester,
  http.Response Function(http.Request) handle, {
  bool writable = true,
}) async {
  await tester.binding.setSurfaceSize(const Size(360, 780));
  addTearDown(() => tester.binding.setSurfaceSize(null));
  final api = LiveApi(
    server,
    client: MockClient((request) async {
      expect(request.url.path, '/api/mobile/v1/profile/asked-skills');
      expect(request.url.queryParameters, {'profileId': 'p1'});
      expect(request.headers['Authorization'], 'Bearer token');
      return handle(request);
    }),
  );
  await tester.pumpWidget(
    MaterialApp(
      home: AskedSkillsScreen(
        api: api,
        device: Device(Uri.parse(server), 'token'),
        profile: 'p1',
        writable: writable,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> tap(WidgetTester tester, Finder finder) async {
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('read-only demand and the minimum posting count', (tester) async {
    var reads = 0;
    await open(tester, (r) {
      expect(r.method, 'GET');
      return reply(view(postings: ++reads == 1 ? 4 : 5));
    }, writable: false);
    expect(find.textContaining('Suggestions appear'), findsOneWidget);
    expect(find.text('Kubernetes'), findsNothing);
    await tap(tester, find.byTooltip('Reload'));
    expect(find.text('Press, Studio'), findsOneWidget);
    expect(find.text('4 of 5 postings'), findsOneWidget);
    expect(find.text('Not here'), findsNothing);
    expect(find.text('Add'), findsNothing);
    expect(find.text("I don't have this"), findsNothing);
  });
  for (final role in [true, false]) {
    testWidgets(
      '${role ? 'Role' : 'Profile'} dismissal and Undo use the latest revision',
      (tester) async {
        final requests = <http.Request>[];
        await open(tester, (r) {
          if (r.method == 'POST') {
            requests.add(r);
            return http.Response('', 204);
          }
          final dismissed = requests.length == 1;
          return reply(
            view(
              version: requests.length + 1,
              hidden: dismissed && !role,
              skipped: dismissed && role,
            ),
          );
        });
        await tap(tester, find.text(role ? 'Not here' : "I don't have this"));
        expect(find.text('Not here'), findsNothing);
        expect(find.text('Kubernetes'), role ? findsOneWidget : findsNothing);
        await tap(tester, find.text('Undo'));
        expect(find.text('Not here'), findsOneWidget);
        expect(requests, hasLength(2));
        expect(requests.first.headers['Idempotency-Key'], isNotEmpty);
        expect(
          requests.last.headers['Idempotency-Key'],
          isNot(requests.first.headers['Idempotency-Key']),
        );
        for (final (i, r) in requests.indexed) {
          expect(jsonDecode(r.body), {
            'revision': '${i + 1}' * 64,
            'key': 'kubernetes',
            'action': role ? 'NOT_HERE' : 'HIDE',
            'on': i == 0,
            if (role) 'roleId': 'r1',
          });
        }
      },
    );
  }
  testWidgets(
    'role question retries the exact evidence and key after a lost response',
    (tester) async {
      final writes = <http.Request>[];
      await open(tester, (r) {
        if (r.method == 'GET') {
          return reply(
            view(covered: writes.isNotEmpty, version: writes.isEmpty ? 1 : 2),
          );
        }
        writes.add(r);
        return http.Response('', writes.length == 1 ? 502 : 204);
      });
      await tap(tester, find.text('Add to role'));
      await tester.enterText(
        find.byKey(const ValueKey('asked-skill-evidence')),
        ' Ran clusters ',
      );
      await tap(tester, find.byKey(const ValueKey('asked-skill-add')));
      expect(
        tester
            .widget<TextButton>(find.widgetWithText(TextButton, 'Add'))
            .onPressed,
        isNull,
      );
      await tap(tester, find.text('Retry change'));
      expect(writes, hasLength(2));
      expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        writes.last.headers['Idempotency-Key'],
        writes.first.headers['Idempotency-Key'],
      );
      expect(writes.last.body, writes.first.body);
      expect(jsonDecode(writes.last.body), {
        'action': 'ADD',
        'key': 'kubernetes',
        'revision': '1' * 64,
        'roleId': 'r1',
        'did': 'Ran clusters',
      });
      expect(find.text('4 of 5 postings · Covered'), findsOneWidget);
      expect(find.text('Add'), findsNothing);
    },
  );
  testWidgets(
    'profile-only add blocks new writes after a conflict or failed readback',
    (tester) async {
      var reads = 0;
      final writes = <Json>[];
      await open(tester, (r) {
        if (r.method == 'GET') {
          if (++reads == 3) return http.Response('', 503);
          return reply(view(version: reads, covered: writes.length == 2));
        }
        writes.add(jsonDecode(r.body) as Json);
        return http.Response('', writes.length == 1 ? 409 : 204);
      });
      for (final i in [1, 2]) {
        await tap(tester, find.text('Add'));
        await tap(tester, find.byKey(const ValueKey('asked-skill-add')));
        expect(writes.last, {
          'action': 'ADD',
          'key': 'kubernetes',
          'revision': '$i' * 64,
        });
        expect(find.text('Retry change'), findsNothing);
        expect(
          tester
              .widget<TextButton>(find.widgetWithText(TextButton, 'Add'))
              .onPressed,
          isNull,
        );
        await tap(tester, find.text('Reload skills'));
      }
      expect(writes, hasLength(2));
      expect(find.text('4 of 5 postings · Covered'), findsOneWidget);
    },
  );
  testWidgets('a stale role leaves the line available to copy after reload', (
    tester,
  ) async {
    var writes = 0;
    await open(tester, (r) {
      if (r.method == 'GET') return reply(view(version: writes + 1));
      writes++;
      return http.Response('', 409);
    });
    await tap(tester, find.text('Add to role'));
    await tester.enterText(
      find.byKey(const ValueKey('asked-skill-evidence')),
      'Ran clusters',
    );
    await tap(tester, find.byKey(const ValueKey('asked-skill-add')));
    await tap(tester, find.text('Reload skills'));
    expect(
      tester.widget<SelectableText>(find.byType(SelectableText)).data,
      'Ran clusters',
    );
    await tap(tester, find.text('Discard line'));
    expect(find.byType(SelectableText), findsNothing);
    expect(writes, 1);
  });
  testWidgets('malformed or cross-profile results never enable writes', (
    tester,
  ) async {
    final good = view();
    final responses = [
      {...good, 'profileId': 'p2'},
      {...good, 'revision': 'bad'},
      {
        ...good,
        'items': [...good['items'], ...good['items']],
      },
      {
        ...good,
        'roles': [
          {'id': 'foreign', 'label': 'Role', 'promptKey': 'unknown'},
        ],
      },
      {...good, 'postings': 3},
      good,
    ];
    await open(tester, (r) => reply(responses.removeAt(0)));
    while (responses.isNotEmpty) {
      expect(find.text('Add'), findsNothing);
      await tap(tester, find.text('Reload skills'));
    }
    expect(find.text('Add'), findsOneWidget);
  });
}
