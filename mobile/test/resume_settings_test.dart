import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/resume_settings.dart';

const origin = 'https://vitae.example';
final device = Device(Uri.parse(origin), 'token', deviceId: 'original');
Json settings() => {
  'profileId': 'p1',
  'revision': 'a' * 64,
  'language': 'Dutch',
  'fit': false,
  'items': 5,
  'projects': 0,
  'themeId': 'editorial',
  'themes': [
    {'id': 'editorial', 'name': 'Editorial'},
    {'id': 'classic', 'name': 'Classic'},
  ],
  'languages': ['English', 'Dutch', 'Arabic'],
};

void main() {
  for (final scenario in ['read only', 'retry', 'stale']) {
    testWidgets('résumé settings: $scenario', (tester) async {
      final state = settings();
      final requests = <http.Request>[];
      final api = LiveApi(
        origin,
        client: MockClient((r) async {
          expect(r.url.queryParameters, {'profileId': 'p1'});
          expect(r.headers['authorization'], 'Bearer token');
          if (r.method == 'GET') return http.Response(jsonEncode(state), 200);
          requests.add(r);
          final body = jsonDecode(r.body);
          if (requests.length == 1) {
            if (scenario == 'retry') return http.Response('', 503);
            state['revision'] = 'b' * 64;
            state['projects'] = 8;
            return http.Response('', 409);
          }
          expect(body, {'revision': state['revision'], 'fit': true});
          state['fit'] = true;
          state['revision'] = 'c' * 64;
          return http.Response('', 204);
        }),
      );
      await tester.pumpWidget(
        MaterialApp(
          home: ResumeSettingsScreen(
            api: api,
            device: device,
            profile: 'p1',
            name: 'Studio',
            writable: scenario != 'read only',
          ),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(String label) async {
        final item = find.text(label);
        await tester.ensureVisible(item);
        await tester.pumpAndSettle();
        await tester.tap(item);
        await tester.pumpAndSettle();
      }

      expect(find.text('Studio'), findsOneWidget);
      if (scenario == 'read only') {
        expect(
          tester.widget<SwitchListTile>(find.byType(SwitchListTile)).onChanged,
          isNull,
        );
        expect(find.text('Save changes'), findsNothing);
        return;
      }
      await tap('Fit to one page');
      await tap('Save changes');
      expect(requests.length, 1);
      if (scenario == 'retry') {
        await tap('Retry same changes');
        expect(requests.first.body, requests.last.body);
        expect(
          requests.first.headers['idempotency-key'],
          requests.last.headers['idempotency-key'],
        );
      } else {
        await tap('Reload settings');
        expect(requests.length, 1);
        await tap('Save changes');
        expect(
          requests.first.headers['idempotency-key'],
          isNot(requests.last.headers['idempotency-key']),
        );
      }
      expect(requests, hasLength(2));
      expect(requests.first.headers['idempotency-key'], hasLength(64));
      expect(state['fit'], true);
    });
  }

  test('reject another profile and invalid selections', () async {
    for (final change in [
      {'profileId': 'p2'},
      {'themeId': 'missing'},
      {'items': 21},
      {'projects': null},
    ]) {
      final api = LiveApi(
        origin,
        client: MockClient(
          (r) async =>
              http.Response(jsonEncode({...settings(), ...change}), 200),
        ),
      );
      await expectLater(
        api.resumeSettings(device, 'p1'),
        throwsFormatException,
      );
    }
  });
}
