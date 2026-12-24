import 'dart:convert';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/schedule_interview.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

void main() {
  for (final outcome in [
    'cancel',
    'changed',
    'success',
    'unknown',
    'move',
    'delete',
    'cancel delete',
  ]) {
    testWidgets('schedule interview: $outcome', (tester) async {
      const origin = 'https://dossier.example';
      const revision = '2026-12-01T12:00:00Z';
      final proof = '1900000000000.${'a' * 64}';
      var current = true;
      final moving = outcome == 'move';
      final removing = outcome.endsWith('delete');
      final now = DateTime.now();
      final previous = moving || removing
          ? DateTime(now.year + 1, 4, 10, 10)
          : null;
      var refreshes = 0;
      final requests = <Map<String, dynamic>>[];
      final api = LiveApi(
        origin,
        client: MockClient((request) async {
          expect(request.method, 'POST');
          expect(
            request.url.path,
            '/api/mobile/v1/applications/app/calendar/${previous == null ? 'schedule' : 'change'}',
          );
          expect(request.url.queryParameters, {'profileId': 'profile'});
          expect(request.headers['Authorization'], 'Bearer token');
          final body = jsonDecode(request.body) as Map<String, dynamic>;
          requests.add(body);
          if (requests.length == 1) {
            return http.Response(
              jsonEncode({
                'summary': 'Interview at Northwind',
                'account': 'jane@example.test',
                'calendar': 'primary',
                'minutes': 45,
                'confirmation': proof,
              }),
              200,
            );
          }
          return http.Response(
            '{"applied":true}',
            outcome == 'unknown' ? 502 : 200,
          );
        }),
      );
      addTearDown(api.close);
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ScheduleInterviewButton(
              api: api,
              device: Device(Uri.parse(origin), 'token'),
              profile: 'profile',
              application: 'app',
              revision: revision,
              previous: previous,
              current: () => current,
              refresh: () => refreshes++,
            ),
          ),
        ),
      );
      Future<void> tap(String label) async {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      await tap(
        removing
            ? 'Remove interview'
            : moving
            ? 'Reschedule interview'
            : 'Schedule interview',
      );
      if (!removing) {
        if (moving) await tap('11');
        await tap('OK');
        await tap('OK');
      }
      expect(find.textContaining('jane@example.test'), findsOneWidget);
      expect(find.textContaining('45 minutes'), findsOneWidget);
      expect(
        requests.single.keys,
        unorderedEquals([
          'start',
          'revision',
          if (previous != null) ...['operation', 'previous'],
        ]),
      );
      if (previous != null) {
        expect(requests.single['previous'], previous.toUtc().toIso8601String());
        expect(requests.single['operation'], moving ? 'move' : 'delete');
        expect(
          requests.single['start'],
          (moving ? DateTime(now.year + 1, 4, 11, 10) : previous)
              .toUtc()
              .toIso8601String(),
        );
      }
      expect(requests.single['revision'], revision);
      if (outcome == 'changed') current = false;
      await tap(
        outcome.startsWith('cancel')
            ? 'Cancel'
            : removing
            ? 'Delete event'
            : moving
            ? 'Move interview'
            : 'Add interview',
      );
      if (outcome.startsWith('cancel') || outcome == 'changed') {
        expect(requests, hasLength(1));
        expect(refreshes, 0);
        return;
      }
      expect(requests, hasLength(2));
      expect(requests.last, {...requests.first, 'confirmation': proof});
      expect(
        find.textContaining(
          outcome == 'unknown'
              ? 'Scheduling unconfirmed'
              : moving
              ? 'Interview rescheduled'
              : removing
              ? 'Interview removed'
              : 'Interview added',
        ),
        findsOneWidget,
      );
      await tap('Close');
      expect(refreshes, 1);
      expect(requests, hasLength(2));
    });
  }
}
