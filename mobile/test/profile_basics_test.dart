import 'dart:convert';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/profile_basics.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

void main() {
  for (final mode in ['shared', 'private', 'readonly', 'wrong profile']) {
    testWidgets('profile basics: $mode', (tester) async {
      const server = 'https://dossier.example';
      final writes = <http.Request>[];
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          expect(r.url.path, '/api/mobile/v1/profile/basics');
          expect(r.url.queryParameters, {'profileId': 'p1'});
          if (r.method == 'GET') {
            return http.Response(
              jsonEncode({
                'profileId': mode == 'wrong profile' ? 'p2' : 'p1',
                'revision': 'a' * 64,
                'basics': {
                  'headline': 'Designer',
                  'summary': '',
                  'name': 'Test',
                  'email': '',
                  'phone': '',
                  'dob': '',
                  'address': '',
                  'city': '',
                  'country': '',
                  'showAge': false,
                  'links': [],
                },
              }),
              200,
            );
          }
          writes.add(r);
          return http.Response(
            '',
            mode == 'private'
                ? 409
                : writes.length == 1
                ? 503
                : 204,
          );
        }),
      );
      await tester.pumpWidget(
        MaterialApp(
          home: ProfileBasicsScreen(
            api: api,
            device: Device(Uri.parse(server), 'token'),
            profile: 'p1',
            name: 'Studio',
            writable: mode != 'readonly',
          ),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(String label) async {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      if (mode == 'wrong profile') {
        expect(find.text('Designer'), findsNothing);
        expect(find.text('Reload profile'), findsOneWidget);
        return;
      }
      if (mode == 'readonly') {
        expect(find.text('Save'), findsNothing);
        expect(
          tester
              .widgetList<TextField>(find.byType(TextField))
              .every((f) => f.readOnly),
          isTrue,
        );
        return;
      }
      final shared = mode == 'shared';
      await tester.enterText(
        find.byType(TextFormField).at(shared ? 2 : 0),
        'Updated',
      );
      await tester.pump();
      await tap('Save');
      if (shared) {
        expect(writes, isEmpty);
        await tap('Cancel');
        expect(writes, isEmpty);
        await tap('Save');
        await tap('Update all');
        expect(jsonDecode(writes.single.body), {
          'revision': 'a' * 64,
          'changes': {'name': 'Updated'},
          'confirmShared': true,
        });
        await tap('Retry save');
        expect(writes, hasLength(2));
        expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
        expect(
          writes.last.headers['Idempotency-Key'],
          writes.first.headers['Idempotency-Key'],
        );
        expect(writes.last.body, writes.first.body);
      } else {
        expect(jsonDecode(writes.single.body), {
          'revision': 'a' * 64,
          'changes': {'headline': 'Updated'},
        });
        expect(find.text('Updated'), findsOneWidget);
        await tap('Reload profile');
        await tap('Reload');
        expect(find.text('Designer'), findsOneWidget);
        expect(writes, hasLength(1));
      }
    });
  }
}
