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

Widget app(
  LiveApi api, {
  bool writable = true,
  bool manage = false,
  bool skills = false,
  bool order = false,
}) => MaterialApp(
  home: ProfileExperienceScreen(
    api: api,
    device: Device(Uri.parse(server), 'token'),
    profile: 'p1',
    writable: writable,
    canManage: manage,
    canLinkSkills: skills,
    readOrder: order,
    canOrder: order && writable,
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

Future<void> choose(WidgetTester tester, String menu, String option) async {
  await tester.tap(find.byTooltip(menu).first);
  await tester.pumpAndSettle();
  await tester.tap(find.text(option));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets(
    'ordering roles includes volunteers and protects unsaved edits without management',
    (tester) async {
      final writes = <http.Request>[];
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          if (r.url.path.endsWith('/experience')) {
            return reply(
              experiencePage([
                experienceRow('a'),
                experienceRow('b', role: 'Mentor', volunteering: true),
              ]),
            );
          }
          expect(r.url.path, '/api/mobile/v1/profile/entry-order');
          expect(r.url.queryParameters, {
            'profileId': 'p1',
            'section': 'experience',
          });
          if (r.method == 'POST') {
            writes.add(r);
            return http.Response('', writes.length == 1 ? 503 : 204);
          }
          return reply({
            'profileId': 'p1',
            'section': 'experience',
            'revision': 'c' * 64,
            'order': writes.isEmpty ? 'date' : 'manual',
            'items': [
              for (final id in writes.isEmpty ? ['b', 'a'] : ['a', 'b'])
                {'id': id, 'revision': firstRevision},
            ],
          });
        }),
      );
      await tester.pumpWidget(app(api, order: true));
      await tester.pumpAndSettle();
      expect(find.byTooltip('Manage role'), findsNothing);
      expect(find.byKey(const ValueKey('experience-card-b')), findsOneWidget);
      await tester.tap(find.text('Change order'));
      await tester.pumpAndSettle();
      expect(find.text('Mentor · Studio · 2021 · Volunteer'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('entry-order-move-down-b')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save order'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Retry change'));
      await tester.pumpAndSettle();
      expect(writes, hasLength(2));
      expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        writes.last.headers['Idempotency-Key'],
        writes.first.headers['Idempotency-Key'],
      );
      expect(writes.last.body, writes.first.body);
      expect(jsonDecode(writes.first.body), {
        'order': 'manual',
        'ids': ['a', 'b'],
        'revision': 'c' * 64,
      });
      expect(find.text('Manual order'), findsOneWidget);
      await tester.enterText(
        find.byKey(const ValueKey('experience-a-role')),
        'Unfinished',
      );
      await tester.pumpAndSettle();
      expect(
        tester
            .widget<TextButton>(find.widgetWithText(TextButton, 'Change order'))
            .onPressed,
        isNull,
      );
      expect(find.text('Save edits before managing roles.'), findsOneWidget);
    },
  );
  testWidgets(
    'only a writable, enabled editor with no pending edits can manage roles',
    (tester) async {
      final api = LiveApi(
        server,
        client: MockClient(
          (_) async => reply(experiencePage([experienceRow('a')])),
        ),
      );
      await tester.pumpWidget(
        app(api, manage: true, writable: false, skills: true),
      );
      await tester.pumpAndSettle();
      expect(find.byTooltip('Manage role'), findsNothing);
      expect(find.byTooltip('Add role'), findsNothing);
      await tester.pumpWidget(app(api));
      await tester.pumpAndSettle();
      expect(find.byTooltip('Manage role'), findsNothing);
      await tester.pumpWidget(app(api, manage: true));
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Manage role'));
      await tester.pumpAndSettle();
      expect(find.text('Manage skills'), findsNothing);
      await tester.tapAt(const Offset(5, 5));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const ValueKey('experience-a-role')),
        'Unfinished',
      );
      await tester.pumpAndSettle();
      expect(find.text('Save edits before managing roles.'), findsOneWidget);
      expect(
        find.byWidgetPredicate((w) => w is PopupMenuButton),
        findsNWidgets(2),
      );
      expect(
        tester
            .widgetList<PopupMenuButton>(
              find.byWidgetPredicate((w) => w is PopupMenuButton),
            )
            .every((menu) => !menu.enabled),
        isTrue,
      );
    },
  );

  testWidgets(
    'retry creates one volunteer role, shows it first and moves it to work',
    (tester) async {
      final writes = <http.Request>[];
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          if (request.method == 'GET') {
            return reply(
              experiencePage([
                experienceRow('a'),
                if (writes.isNotEmpty)
                  experienceRow(
                    'z',
                    role: '',
                    company: '',
                    volunteering: writes.length < 3,
                  ),
              ]),
            );
          }
          writes.add(request);
          if (writes.length == 1) return http.Response('', 503);
          if (writes.length == 2) return reply({'id': 'z'});
          return http.Response('', 204);
        }),
      );
      await tester.pumpWidget(app(api, manage: true));
      await tester.pumpAndSettle();
      await choose(tester, 'Add role', 'Add volunteer role');
      expect(writes, hasLength(1));
      await tester.tap(find.text('Retry change'));
      await tester.pumpAndSettle();
      expect(writes, hasLength(2));
      expect(writes.first.url.path, '/api/mobile/v1/profile/experience/manage');
      expect(writes.first.url.queryParameters, {'profileId': 'p1'});
      expect(jsonDecode(writes.first.body), {
        'action': 'CREATE',
        'volunteering': true,
      });
      expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        writes.last.headers['Idempotency-Key'],
        writes.first.headers['Idempotency-Key'],
      );
      expect(writes.last.body, writes.first.body);
      expect(
        find.byKey(const ValueKey('experience-z-role')).hitTestable(),
        findsOneWidget,
      );
      await choose(tester, 'Manage role', 'Move to work experience');
      expect(jsonDecode(writes.last.body), {
        'action': 'VOLUNTEER',
        'id': 'z',
        'revision': firstRevision,
        'volunteering': false,
      });
      expect(
        writes.last.headers['Idempotency-Key'],
        isNot(writes.first.headers['Idempotency-Key']),
      );
    },
  );

  testWidgets(
    'remove confirms a complete snapshot; Undo reuses the same key and evidence',
    (tester) async {
      final row = experienceRow('a', volunteering: true);
      final writes = <http.Request>[];
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          if (request.method == 'POST') {
            writes.add(request);
            return http.Response('', 204);
          }
          if (request.url.path.endsWith('/manage')) {
            expect(request.url.queryParameters, {'profileId': 'p1', 'id': 'a'});
            return reply({
              'profileId': 'p1',
              'entry': row,
              'skills': [],
              'skillIds': ['s1', 's2'],
            });
          }
          return reply(experiencePage([if (writes.length != 1) row]));
        }),
      );
      await tester.pumpWidget(app(api, manage: true));
      await tester.pumpAndSettle();
      await choose(tester, 'Manage role', 'Remove role');
      expect(writes, isEmpty);
      await tester.tap(find.text('Remove role'));
      await tester.pumpAndSettle();
      expect(find.text('No experience entries saved.'), findsOneWidget);
      await tester.tap(find.text('Undo'));
      await tester.pumpAndSettle();
      expect(find.text('Undo'), findsNothing);
      expect(writes, hasLength(2));
      expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        writes.last.headers['Idempotency-Key'],
        writes.first.headers['Idempotency-Key'],
      );
      for (final (index, action) in ['REMOVE', 'RESTORE'].indexed) {
        expect(jsonDecode(writes[index].body), {
          'action': action,
          'entry': row,
          'skillIds': ['s1', 's2'],
        });
      }
    },
  );

  testWidgets(
    'reload after an unconfirmed deletion keeps Undo without resending',
    (tester) async {
      final row = experienceRow('a');
      final writes = <http.Request>[];
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          if (request.method == 'POST') {
            writes.add(request);
            return http.Response('', writes.length == 1 ? 503 : 204);
          }
          if (request.url.path.endsWith('/manage')) {
            return reply({
              'profileId': 'p1',
              'entry': row,
              'skills': [],
              'skillIds': [],
            });
          }
          return reply(experiencePage([if (writes.length != 1) row]));
        }),
      );
      await tester.pumpWidget(app(api, manage: true));
      await tester.pumpAndSettle();
      await choose(tester, 'Manage role', 'Remove role');
      await tester.tap(find.text('Remove role'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Reload profile'));
      await tester.pumpAndSettle();
      expect(writes, hasLength(1));
      expect(find.text('Undo'), findsOneWidget);
      await tester.tap(find.text('Undo'));
      await tester.pumpAndSettle();
      expect(jsonDecode(writes.last.body)['action'], 'RESTORE');
      expect(
        writes.last.headers['Idempotency-Key'],
        writes.first.headers['Idempotency-Key'],
      );
      expect(find.text('Undo'), findsNothing);
    },
  );

  for (final revision in [firstRevision, nextRevision]) {
    testWidgets(
      'changed details stop removal before confirmation ($revision)',
      (tester) async {
        var writes = 0;
        final api = LiveApi(
          server,
          client: MockClient((r) async {
            if (r.method != 'GET') writes++;
            if (r.url.path.endsWith('/manage')) {
              return reply({
                'profileId': 'p1',
                'entry': experienceRow(
                  'a',
                  revision: revision,
                  role: 'Changed',
                ),
                'skills': [],
                'skillIds': [],
              });
            }
            return reply(experiencePage([experienceRow('a')]));
          }),
        );
        await tester.pumpWidget(app(api, manage: true));
        await tester.pumpAndSettle();
        await choose(tester, 'Manage role', 'Remove role');
        expect(
          find.text('This role has changed. Reload your profile.'),
          findsOneWidget,
        );
        expect(find.text('Remove this role?'), findsNothing);
        expect(writes, 0);
      },
    );
  }

  testWidgets(
    'searches a large skill list, unlinks and attaches with fresh evidence',
    (tester) async {
      await tester.binding.setSurfaceSize(const Size(360, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final writes = <http.Request>[];
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          if (r.method == 'POST') {
            writes.add(r);
            return http.Response('', 204);
          }
          final row = experienceRow(
            'a',
            revision: writes.isEmpty ? firstRevision : nextRevision,
          );
          if (r.url.path.endsWith('/manage')) {
            return reply({
              'profileId': 'p1',
              'entry': row,
              'skillIds': [if (writes.isEmpty) 's998'],
              'skills': [
                for (var i = 0; i < 999; i++) {'id': 's$i', 'name': 'Skill $i'},
              ],
            });
          }
          return reply(experiencePage([row]));
        }),
      );
      await tester.pumpWidget(app(api, manage: true, skills: true));
      await tester.pumpAndSettle();
      for (final name in ['Skill 998', ' Writing ']) {
        await choose(tester, 'Manage role', 'Manage skills');
        await tester.enterText(
          find.descendant(
            of: find.byType(AlertDialog),
            matching: find.byType(TextField),
          ),
          name,
        );
        await tester.pumpAndSettle();
        await tester.tap(
          find.text(writes.isEmpty ? 'Skill 998' : 'Add and link skill').last,
        );
        await tester.pumpAndSettle();
      }
      expect(writes, hasLength(2));
      expect(jsonDecode(writes.first.body), {
        'action': 'LINK',
        'id': 'a',
        'revision': firstRevision,
        'skillIds': ['s998'],
        'skillId': 's998',
        'attached': false,
      });
      expect(jsonDecode(writes.last.body), {
        'action': 'ATTACH',
        'id': 'a',
        'revision': nextRevision,
        'skillIds': [],
        'name': 'Writing',
      });
    },
  );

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
