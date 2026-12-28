import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/draft_appearance.dart';

const origin = 'https://vitae.example';
final device = Device(Uri.parse(origin), 'secret', deviceId: 'pair');
Json draft() => {
  'applicationId': 'a',
  'profileId': 'p',
  'revision': 'a' * 64,
  'themeId': '',
  'mixed': true,
  'resume': true,
  'photo': 'DEFAULT',
  'layout': 'DEFAULT',
  'themes': [
    {'id': 'classic', 'name': 'Classic'},
  ],
};

void main() {
  for (final scenario in [
    'retry',
    'conflict',
    'read only',
    'lost scope',
    'letter',
    'removed theme',
  ]) {
    testWidgets('draft appearance: $scenario', (tester) async {
      final state = draft();
      if (scenario == 'letter') {
        state['resume'] = false;
        state['mixed'] = false;
      }
      final writes = <http.Request>[];
      var current = true;
      final api = LiveApi(
        origin,
        client: MockClient((r) async {
          expect(r.url.path, '/api/mobile/v1/applications/a/draft-appearance');
          expect(r.url.queryParameters, {'profileId': 'p'});
          expect(r.headers['authorization'], 'Bearer secret');
          if (r.method == 'GET') return http.Response(jsonEncode(state), 200);
          writes.add(r);
          if (writes.length == 1) {
            if (scenario == 'retry') return http.Response('', 503);
            if (scenario == 'conflict' || scenario == 'removed theme') {
              state['revision'] = 'b' * 64;
              if (scenario == 'removed theme') state['themes'] = [];
              return http.Response('', 409);
            }
          }
          return http.Response('', 204);
        }),
      );
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (context) => TextButton(
                onPressed: () => showDialog<bool>(
                  context: context,
                  builder: (_) => DraftAppearanceDialog(
                    api: api,
                    device: device,
                    profile: 'p',
                    application: 'a',
                    writable: scenario != 'read only',
                    current: () => current,
                  ),
                ),
                child: const Text('Open'),
              ),
            ),
          ),
        ),
      );
      Future<void> tap(String label) async {
        final target = find.text(label).last;
        await tester.ensureVisible(target);
        await tester.pumpAndSettle();
        await tester.tap(target);
        await tester.pumpAndSettle();
      }

      await tap('Open');
      if (scenario == 'read only') {
        expect(find.text('Save appearance'), findsNothing);
        for (final field in tester.widgetList<DropdownButton<String>>(
          find.byType(DropdownButton<String>),
        )) {
          expect(field.onChanged, isNull);
        }
        await tap('Close');
        expect(writes, isEmpty);
        return;
      }
      if (scenario == 'letter' || scenario == 'removed theme') {
        if (scenario == 'letter') {
          expect(find.text('Résumé photo'), findsNothing);
        }
        await tap(
          scenario == 'letter' ? 'Profile theme' : 'Keep separate themes',
        );
        await tap('Classic');
      } else {
        await tap('Profile preference');
        await tap('Hide photo');
      }
      if (scenario == 'lost scope') current = false;
      await tap('Save appearance');
      if (scenario == 'lost scope') {
        expect(writes, isEmpty);
        return;
      }
      expect(writes, hasLength(1));
      expect(jsonDecode(writes.first.body), {
        'revision': 'a' * 64,
        if (scenario == 'letter' || scenario == 'removed theme')
          'themeId': 'classic'
        else
          'photo': 'HIDE',
      });
      expect(writes.first.headers['idempotency-key'], hasLength(64));
      if (scenario == 'retry') {
        await tap('Retry same changes');
        expect(writes, hasLength(2));
        expect(writes.last.body, writes.first.body);
        expect(
          writes.last.headers['idempotency-key'],
          writes.first.headers['idempotency-key'],
        );
      } else if (scenario != 'letter') {
        await tap('Reload');
        expect(writes, hasLength(1));
        if (scenario == 'removed theme') {
          expect(find.text('Unavailable theme'), findsOneWidget);
          expect(
            tester.widget<FilledButton>(find.byType(FilledButton)).onPressed,
            isNull,
          );
          await tap('Discard changes');
        } else {
          await tap('Save appearance');
          expect(jsonDecode(writes.last.body), {
            'revision': 'b' * 64,
            'photo': 'HIDE',
          });
          expect(
            writes.last.headers['idempotency-key'],
            isNot(writes.first.headers['idempotency-key']),
          );
        }
      }
      expect(find.byType(DraftAppearanceDialog), findsNothing);
    });
  }

  test('reject mis-scoped or contradictory draft projections', () async {
    for (final change in [
      {'applicationId': 'b'},
      {'profileId': 'q'},
      {'themeId': 'classic'},
      {'photo': 'ALLOW'},
      {'resume': false},
      {'layout': 'hidden'},
    ]) {
      final api = LiveApi(
        origin,
        client: MockClient(
          (_) async => http.Response(jsonEncode({...draft(), ...change}), 200),
        ),
      );
      await expectLater(
        api.draftAppearance(device, 'p', 'a'),
        throwsFormatException,
      );
    }
  });
}
