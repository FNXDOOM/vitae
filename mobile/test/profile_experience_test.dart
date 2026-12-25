import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/profile_experience.dart';

const server = 'https://dossier.example';
const firstRevision = '2026-12-19T12:00:00Z';
const nextRevision = '2026-12-20T12:00:00Z';

http.Response reply(Object body, [int status = 200]) =>
    http.Response.bytes(utf8.encode(jsonEncode(body)), status);

Map<String, dynamic> experienceRow(
  String id, {
  String revision = firstRevision,
  String role = 'Designer',
  String company = 'Studio',
  bool volunteering = false,
  bool current = false,
}) => {
  'id': id,
  'revision': revision,
  'volunteering': volunteering,
  'role': role,
  'company': company,
  'location': 'Berlin',
  'descriptor': 'Editorial design',
  'bullets': 'Edited books\nLed reviews',
  'startYear': 2021,
  'startMonth': 3,
  'endYear': null,
  'endMonth': null,
  'current': current,
};

Map<String, dynamic> experiencePage(
  List<Map<String, dynamic>> items, {
  String profileId = 'p1',
  String? nextCursor,
}) => {'profileId': profileId, 'items': items, 'nextCursor': nextCursor};

Widget app(LiveApi api, {bool writable = true}) => MaterialApp(
  home: ProfileExperienceScreen(
    api: api,
    device: Device(Uri.parse(server), 'token'),
    profile: 'p1',
    writable: writable,
  ),
);

Future<void> editField(
  WidgetTester tester,
  String entryId,
  String field,
  String value,
) async {
  final finder = find.byKey(ValueKey('experience-$entryId-$field'));
  await tester.ensureVisible(finder);
  await tester.enterText(finder, value);
  await tester.pump();
}

Future<void> saveEntry(WidgetTester tester, String id) async {
  final finder = find.byKey(ValueKey('experience-save-$id'));
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('loads all experience pages and displays volunteer read-only', (
    tester,
  ) async {
    final reads = <http.Request>[];
    final api = LiveApi(
      server,
      client: MockClient((request) async {
        reads.add(request);
        expect(request.method, 'GET');
        expect(request.url.path, '/api/mobile/v1/profile/experience');
        if (reads.length == 1) {
          expect(request.url.queryParameters, {'profileId': 'p1'});
          return reply(
            experiencePage([
              experienceRow('e1', volunteering: true),
            ], nextCursor: 'e1'),
          );
        }
        expect(request.url.queryParameters, {'profileId': 'p1', 'after': 'e1'});
        return reply(experiencePage([experienceRow('e2')]));
      }),
    );

    await tester.pumpWidget(app(api, writable: false));
    await tester.pumpAndSettle();

    expect(reads, hasLength(2));
    expect(find.text('Yes'), findsOneWidget);
    await tester.drag(find.byType(ListView), const Offset(0, -850));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('experience-card-e2')), findsOneWidget);
    expect(find.text('No'), findsOneWidget);
    expect(find.text('Save'), findsNothing);
    expect(
      tester
          .widgetList<TextField>(find.byType(TextField))
          .every((field) => field.readOnly),
      isTrue,
    );
  });

  testWidgets('saves one existing entry with all dates and no volunteering', (
    tester,
  ) async {
    final writes = <http.Request>[];
    var reads = 0;
    final api = LiveApi(
      server,
      client: MockClient((request) async {
        if (request.method == 'GET') {
          reads += 1;
          return reply(
            experiencePage([
              experienceRow(
                'e1',
                revision: reads == 1 ? firstRevision : nextRevision,
                role: reads == 1 ? 'Designer' : 'Lead Designer',
                volunteering: true,
              ),
            ]),
          );
        }
        writes.add(request);
        expect(request.method, 'POST');
        expect(request.url.path, '/api/mobile/v1/profile/experience');
        expect(request.url.queryParameters, {'profileId': 'p1'});
        expect(request.headers['Idempotency-Key'], isNotEmpty);
        return http.Response('', 204);
      }),
    );

    await tester.pumpWidget(app(api));
    await tester.pumpAndSettle();
    await editField(tester, 'e1', 'role', 'Lead Designer');
    await saveEntry(tester, 'e1');

    expect(reads, 2);
    expect(writes, hasLength(1));
    expect(jsonDecode(writes.single.body), {
      'id': 'e1',
      'revision': firstRevision,
      'role': 'Lead Designer',
      'company': 'Studio',
      'location': 'Berlin',
      'descriptor': 'Editorial design',
      'bullets': 'Edited books\nLed reviews',
      'startYear': 2021,
      'startMonth': 3,
      'endYear': null,
      'endMonth': null,
      'current': false,
    });
    expect(jsonDecode(writes.single.body), isNot(contains('volunteering')));
  });

  testWidgets('retries an unconfirmed save with the same key and body', (
    tester,
  ) async {
    final writes = <http.Request>[];
    final api = LiveApi(
      server,
      client: MockClient((request) async {
        if (request.method == 'GET') {
          return reply(experiencePage([experienceRow('e1')]));
        }
        writes.add(request);
        return http.Response('', writes.length == 1 ? 503 : 204);
      }),
    );

    await tester.pumpWidget(app(api));
    await tester.pumpAndSettle();
    await editField(tester, 'e1', 'role', 'Lead Designer');
    await saveEntry(tester, 'e1');

    expect(find.text('Retry save'), findsOneWidget);
    await saveEntry(tester, 'e1');

    expect(writes, hasLength(2));
    expect(
      writes[1].headers['Idempotency-Key'],
      writes[0].headers['Idempotency-Key'],
    );
    expect(writes[1].body, writes[0].body);
  });

  testWidgets('a stale conflict blocks edits until reload', (tester) async {
    var reads = 0;
    var writes = 0;
    final api = LiveApi(
      server,
      client: MockClient((request) async {
        if (request.method == 'GET') {
          reads += 1;
          return reply(
            experiencePage([
              experienceRow(
                'e1',
                role: reads == 1 ? 'Designer' : 'Updated elsewhere',
                revision: reads == 1 ? firstRevision : nextRevision,
              ),
            ]),
          );
        }
        writes += 1;
        return http.Response('', 409);
      }),
    );

    await tester.pumpWidget(app(api));
    await tester.pumpAndSettle();
    await editField(tester, 'e1', 'role', 'My edit');
    await saveEntry(tester, 'e1');

    expect(writes, 1);
    expect(
      find.text('Experience changed elsewhere. Copy edits before reloading.'),
      findsOneWidget,
    );
    expect(
      tester
          .widget<TextField>(
            find.descendant(
              of: find.byKey(const ValueKey('experience-e1-role')),
              matching: find.byType(TextField),
            ),
          )
          .readOnly,
      isTrue,
    );

    await tester.tap(find.text('Reload profile'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Reload'));
    await tester.pumpAndSettle();

    expect(reads, 2);
    expect(writes, 1);
    expect(find.text('Updated elsewhere'), findsWidgets);
  });

  testWidgets('rejects out-of-range dates without sending a write', (
    tester,
  ) async {
    var writes = 0;
    final api = LiveApi(
      server,
      client: MockClient((request) async {
        if (request.method == 'GET') {
          return reply(experiencePage([experienceRow('e1')]));
        }
        writes += 1;
        return http.Response('', 204);
      }),
    );

    await tester.pumpWidget(app(api));
    await tester.pumpAndSettle();
    await editField(tester, 'e1', 'start-year', '1899');
    await saveEntry(tester, 'e1');

    expect(writes, 0);
    expect(find.text('Use a value from 1900 to 2100.'), findsOneWidget);
  });
}
