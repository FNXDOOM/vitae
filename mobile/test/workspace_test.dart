import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/workspace.dart';
import 'package:vitae_mobile/features/workspace_tracking.dart';
import 'package:vitae_mobile/design/tokens.dart';

void main() {
  const origin = 'https://server.example';
  final device = Device(Uri.parse(origin), 'token', deviceId: 'phone');
  Json state(String app) => {
    'area': 'facts',
    'applicationId': app,
    'profileId': 'one',
    'revision': 'a' * 64,
    'items': [
      {'id': 'item', 'text': 'Original fact', 'sort': 12},
    ],
  };

  for (final area in ['postings', 'agent', 'preferences', 'gap']) {
    testWidgets('$area opens inside the live workspace with one scroll view', (
      tester,
    ) async {
      final api = LiveApi(
        origin,
        client: MockClient(
          (_) async => http.Response(
            jsonEncode({
              ...state(''),
              'area': area,
              'items': [],
              'searches': [],
              'profiles': [],
              'days': 7,
              'period': '30d',
              'accepted': false,
              'note': '',
              'hidden': false,
              'employers': [],
              'settings': {
                'enabled': false,
                'autoDraft': false,
                'hour': 7,
                'maxScores': 10,
                'maxDrafts': 3,
                'covers': 'any',
              },
            }),
            200,
          ),
        ),
      );
      addTearDown(api.close);
      await tester.pumpWidget(
        MaterialApp(
          home: WorkspaceScreen(
            api: api,
            device: device,
            profile: 'one',
            area: area,
            subject: 'Test profile',
            capabilities: {'workspace.$area.read': true},
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Reload'), findsNothing);
      expect(find.byType(ListView), findsOneWidget);
      expect(tester.takeException(), isNull);
    });
  }

  test('rejects a projection returned for another application', () async {
    final api = LiveApi(
      origin,
      client: MockClient(
        (_) async => http.Response(jsonEncode(state('wrong')), 200),
      ),
    );
    addTearDown(api.close);
    await expectLater(
      api.readWorkspace(device, 'one', 'facts', application: 'app'),
      throwsFormatException,
    );
  });

  testWidgets('tracking a sent application preserves the link and retry key', (
    tester,
  ) async {
    final writes = <http.Request>[];
    final api = LiveApi(
      origin,
      client: MockClient((r) async {
        if (r.method == 'GET') {
          return http.Response(
            jsonEncode({
              'profileId': 'one',
              'area': 'startups',
              'applicationId': '',
              'revision': 'a' * 64,
              'items': [
                {
                  'id': 'startup',
                  'linkable': true,
                  'company': 'Northwind',
                  'notes': '',
                  'summary': '',
                  'status': 'NEW',
                },
              ],
            }),
            200,
          );
        }
        writes.add(r);
        if (writes.length == 1) return http.Response('', 503);
        return http.Response(
          jsonEncode({
            'profileId': 'one',
            'id': 'a',
            'company': 'Northwind',
            'role': 'Engineer',
            'status': 'SENT',
            'sentAt': '2025-01-01T12:00:00Z',
            'revision': '2025-01-01T12:00:00Z',
            'location': '',
            'mode': '',
            'postingUrl': '',
            'salary': '',
          }),
          200,
        );
      }),
    );
    addTearDown(api.close);
    await tester.pumpWidget(
      MaterialApp(
        home: WorkspaceTracking(
          api: api,
          device: device,
          profile: 'one',
          subject: 'Backend',
          capabilities: const {
            'applications.create': true,
            'applications.firstSend': true,
            'workspace.applications.change': true,
            'workspace.startups.change': true,
          },
        ),
      ),
    );
    Future<void> tap(String label) async {
      await tester.ensureVisible(find.text(label).last);
      await tester.tap(find.text(label).last);
      await tester.pumpAndSettle();
    }

    await tester.enterText(
      find.byKey(const ValueKey('track-role')),
      'Engineer',
    );
    await tester.tap(find.byType(DropdownButtonFormField<DossierStage>));
    await tester.pumpAndSettle();
    await tap('Sent');
    await tap('Save application');
    expect(writes, isEmpty);
    await tester.enterText(
      find.byKey(const ValueKey('track-sentOn')),
      '2025-01-01',
    );
    await tap('Link startup');
    await tap('Northwind');
    await tap('Save application');
    await tap('Retry same request');
    expect(writes.length, 2);
    expect(
      writes.first.headers['idempotency-key'],
      writes.last.headers['idempotency-key'],
    );
    expect(writes.first.body, writes.last.body);
    expect(jsonDecode(writes.first.body), {
      'profileId': 'one',
      'role': 'Engineer',
      'status': 'SENT',
      'sentOn': '2025-01-01',
      'startupId': 'startup',
      'linkRevision': 'a' * 64,
    });
  });

  testWidgets('disabled area does not issue a request', (tester) async {
    var calls = 0;
    final api = LiveApi(
      origin,
      client: MockClient((_) async {
        calls++;
        return http.Response('', 403);
      }),
    );
    addTearDown(api.close);
    await tester.pumpWidget(
      MaterialApp(
        home: WorkspaceScreen(
          api: api,
          device: device,
          profile: 'one',
          area: 'facts',
          capabilities: const {},
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(calls, 0);
    expect(find.text('This section is unavailable.'), findsOneWidget);
  });

  testWidgets(
    'lost removal retries the same body and key; refresh failure only retries reads; Undo binds the removal',
    (tester) async {
      final requests = <http.Request>[];
      var gets = 0;
      final api = LiveApi(
        origin,
        client: MockClient((r) async {
          expect(r.url.queryParameters, {
            'area': 'facts',
            'profileId': 'one',
            'applicationId': 'app',
          });
          expect(r.headers['authorization'], 'Bearer token');
          if (r.method == 'GET') {
            gets++;
            if (gets == 2) return http.Response('', 503);
            final data = state('app');
            if (gets == 3) {
              data['items'] = [];
              data['revision'] = 'b' * 64;
            }
            return http.Response(jsonEncode(data), 200);
          }
          requests.add(r);
          if (requests.length == 1) throw http.ClientException('Lost reply');
          if (requests.length == 2) return http.Response('', 429);
          return http.Response('{"ok":true}', 200);
        }),
      );
      addTearDown(api.close);
      await tester.pumpWidget(
        MaterialApp(
          home: WorkspaceScreen(
            api: api,
            device: device,
            profile: 'one',
            area: 'facts',
            application: 'app',
            capabilities: const {
              'workspace.facts.read': true,
              'workspace.facts.change': true,
            },
          ),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(String label) async {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      await tap('Remove');
      await tap('Retry same request');
      expect(find.text('Retry same request'), findsOneWidget);
      await tap('Retry same request');
      expect(requests.length, 3);
      expect(requests[1].body, requests[0].body);
      expect(requests[2].body, requests[0].body);
      final key = requests[0].headers['idempotency-key'];
      expect(key, isNotNull);
      expect(requests[1].headers['idempotency-key'], key);
      expect(requests[2].headers['idempotency-key'], key);
      await tap('Reload');
      expect(requests.length, 3);
      await tap('Undo last removal');
      expect(jsonDecode(requests.last.body), {
        'action': 'UNDO',
        'revision': 'b' * 64,
        'id': 'item',
        'text': 'Original fact',
        'sort': 12,
        'removalKey': key,
      });
      expect(requests.last.headers['idempotency-key'], isNot(key));
      expect(find.text('Original fact'), findsOneWidget);
    },
  );
}
