import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/profile_entries.dart';

const server = 'https://vitae.example';

Json entry(bool project, {String id = 'one'}) => {
  'id': id,
  'revision': '2026-12-19T12:00:00Z',
  'startYear': 2020,
  'startMonth': null,
  'endYear': null,
  'endMonth': null,
  'current': true,
  if (project) ...{
    'name': 'Edition',
    'link': 'https://example.org',
    'bullets': 'Line one\nLine two',
    'skillIds': ['s1'],
  } else ...{
    'degree': 'MA',
    'school': 'Arts',
    'notes': 'One\nTwo',
  },
};

http.Response reply(Json value) =>
    http.Response.bytes(utf8.encode(jsonEncode(value)), 200);
http.Response page(
  List<Json> rows, {
  String? next,
  String profile = 'p1',
  List<Json>? skills,
}) => reply({
  'profileId': profile,
  'items': rows,
  'nextCursor': next,
  'skills': ?skills,
});

Future<void> open(
  WidgetTester tester,
  Future<http.Response> Function(http.Request) send, {
  bool project = true,
  EntrySection? section,
  bool writable = true,
  bool link = false,
  bool order = false,
}) async {
  await tester.binding.setSurfaceSize(const Size(360, 780));
  addTearDown(() => tester.binding.setSurfaceSize(null));
  await tester.pumpWidget(
    MaterialApp(
      home: ProfileEntriesScreen(
        api: LiveApi(server, client: MockClient(send)),
        device: Device(Uri.parse(server), 'token'),
        profile: 'p1',
        section:
            section ??
            (project ? EntrySection.projects : EntrySection.education),
        writable: writable,
        canLinkSkills: link,
        readOrder: order,
        canOrder: order && writable,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> tap(WidgetTester tester, Finder target) async {
  await tester.ensureVisible(target);
  await tester.pumpAndSettle();
  await tester.tap(target);
  await tester.pumpAndSettle();
}

Json resumeEntry(EntrySection section, String id) => {
  'id': id,
  'revision': '2026-12-19T12:00:00Z',
  'onResumes': false,
  'link': 'https://example.org',
  if (section == EntrySection.publications)
    'citation': '**Paper $id**\nSecond line'
  else ...{
    'name': 'Certification $id',
    'credentialId': 'ref-$id',
    'issuer': 'Studio',
    'year': 2024,
    'month': null,
    'expiryYear': null,
    'expiryMonth': null,
  },
};

void main() {
  test(
    'invalid order responses never partially rearrange the paged entries',
    () async {
      final rows = [entry(true, id: 'a'), entry(true, id: 'b')];
      final clock = {'id': 'b', 'revision': rows.first['revision']};
      final data = {
        'profileId': 'p1',
        'section': 'projects',
        'revision': 'a' * 64,
        'order': 'manual',
        'items': [
          clock,
          {...clock, 'id': 'a'},
        ],
      };
      final device = Device(Uri.parse(server), 'token');
      for (final invalid in <Json>[
        {
          'items': [clock, clock],
        },
        {
          'items': [clock],
        },
        {
          'items': [
            clock,
            {...clock, 'id': 'foreign'},
          ],
        },
        {'order': 'other'},
        {'profileId': 'p2'},
        {'section': 'experience'},
        {'revision': 'invalid'},
      ]) {
        final api = LiveApi(
          server,
          client: MockClient((_) async => reply({...data, ...invalid})),
        );
        await expectLater(
          api.applyEntryOrder<Json>(
            device,
            'p1',
            'projects',
            rows,
            id: (row) => row['id'],
            revision: (row) => row['revision'],
          ),
          throwsA(anyOf(isA<FormatException>(), isA<LiveError>())),
        );
        expect(rows.map((row) => row['id']), ['a', 'b']);
      }
    },
  );
  for (final project in [true, false]) {
    final section = project ? 'projects' : 'education';
    testWidgets(
      '$section orders across pages and retries a lost response once',
      (tester) async {
        final requests = <http.Request>[];
        final first = entry(project, id: 'a');
        final second = entry(project, id: 'b');
        await open(
          tester,
          (r) async {
            if (r.url.path.endsWith('/$section')) {
              return r.url.queryParameters['after'] == 'a'
                  ? page([second])
                  : page([first], next: 'a');
            }
            expect(r.url.path, '/api/mobile/v1/profile/entry-order');
            expect(r.url.queryParameters, {
              'profileId': 'p1',
              'section': section,
            });
            if (r.method == 'POST') {
              requests.add(r);
              return http.Response('', requests.length == 1 ? 502 : 204);
            }
            final manual = requests.length == 2;
            return reply({
              'profileId': 'p1',
              'section': section,
              'order': manual ? 'manual' : 'date',
              'revision': (manual ? 'b' : 'a') * 64,
              'items': [
                for (final id in manual ? ['a', 'b'] : ['b', 'a'])
                  {'id': id, 'revision': first['revision']},
              ],
            });
          },
          project: project,
          order: true,
        );
        double top(String id) => tester.getTopLeft(find.byKey(ValueKey(id))).dy;
        expect(top('b'), lessThan(top('a')));
        await tap(tester, find.text('Change order'));
        await tap(
          tester,
          find.byKey(const ValueKey('entry-order-move-down-b')),
        );
        await tap(tester, find.text('Save order'));
        await tap(tester, find.text('Retry change'));
        expect(requests, hasLength(2));
        expect(requests.first.body, requests.last.body);
        expect(requests.first.headers['Idempotency-Key'], isNotEmpty);
        expect(
          requests.first.headers['Idempotency-Key'],
          requests.last.headers['Idempotency-Key'],
        );
        expect(jsonDecode(requests.last.body), {
          'order': 'manual',
          'revision': 'a' * 64,
          'ids': ['a', 'b'],
        });
        expect(top('a'), lessThan(top('b')));
        await tap(tester, find.text('Change order'));
        await tap(tester, find.text('Sort by date'));
        expect(jsonDecode(requests.last.body), {
          'order': 'date',
          'revision': 'b' * 64,
        });
        expect(top('b'), lessThan(top('a')));
      },
    );
  }
  testWidgets(
    'read-only order fails closed on changed revisions until reload',
    (tester) async {
      var reads = 0;
      final item = entry(true);
      await open(
        tester,
        (r) async {
          expect(r.method, 'GET');
          if (!r.url.path.endsWith('entry-order')) return page([item]);
          reads++;
          return reply({
            'profileId': 'p1',
            'section': 'projects',
            'revision': 'a' * 64,
            'order': 'manual',
            'items': [
              {
                'id': 'one',
                'revision': reads == 1
                    ? '2026-12-20T12:00:00Z'
                    : item['revision'],
              },
            ],
          });
        },
        order: true,
        writable: false,
      );
      expect(find.text('Edition'), findsNothing);
      await tap(tester, find.text('Reload entries'));
      expect(find.text('Edition'), findsOneWidget);
      expect(find.text('Manual order'), findsOneWidget);
      expect(find.text('Change order'), findsNothing);
    },
  );

  testWidgets(
    'an ordering conflict requires a fresh list before another write',
    (tester) async {
      final item = entry(true);
      var writes = 0;
      await open(tester, (r) async {
        if (!r.url.path.endsWith('entry-order')) return page([item]);
        if (r.method == 'POST') {
          writes++;
          return http.Response('', 409);
        }
        return reply({
          'profileId': 'p1',
          'section': 'projects',
          'revision': 'a' * 64,
          'order': 'date',
          'items': [
            {'id': 'one', 'revision': item['revision']},
          ],
        });
      }, order: true);
      await tap(tester, find.text('Change order'));
      await tap(tester, find.text('Save order'));
      expect(find.text('Retry change'), findsNothing);
      expect(
        tester
            .widget<TextButton>(find.widgetWithText(TextButton, 'Change order'))
            .onPressed,
        isNull,
      );
      await tap(tester, find.text('Reload entries'));
      expect(writes, 1);
      expect(
        tester
            .widget<TextButton>(find.widgetWithText(TextButton, 'Change order'))
            .onPressed,
        isNotNull,
      );
    },
  );

  const reference = <String, dynamic>{
    'id': 'ref-1',
    'revision': '2026-12-19T12:00:00Z',
    'name': 'Robin',
    'relation': 'Former manager',
    'company': 'Studio',
    'email': 'robin+print@example.test',
    'phone': '+1 555 0100 ext. 9',
  };
  const refs = EntrySection.references;
  final referenceMenu = find.byTooltip('Manage reference');
  testWidgets('reference list keeps phone and email inside read-only details', (
    tester,
  ) async {
    final calls = <http.Request>[];
    await open(
      tester,
      (r) async {
        calls.add(r);
        return page([reference]);
      },
      section: refs,
      writable: false,
    );
    expect(find.text('Former manager · Studio'), findsOneWidget);
    expect(find.text(reference['email']), findsNothing);
    expect(find.text(reference['phone']), findsNothing);
    expect(referenceMenu, findsNothing);
    expect(find.byTooltip('Add reference'), findsNothing);
    await tap(tester, find.text('Robin'));
    expect(find.text(reference['email']), findsOneWidget);
    expect(find.text(reference['phone']), findsOneWidget);
    expect(find.text('Save'), findsNothing);
    expect(calls.single.url.path, '/api/mobile/v1/profile/references');
    expect(calls.single.url.queryParameters, {'profileId': 'p1'});
  });

  testWidgets('retrying Add opens the appended reference across pages', (
    tester,
  ) async {
    final writes = <http.Request>[];
    final blank = {
      ...reference,
      'id': 'ref-2',
      for (final key in ['name', 'relation', 'company', 'email', 'phone'])
        key: '',
    };
    await open(tester, (r) async {
      if (r.method == 'GET') {
        if (r.url.queryParameters['after'] == 'ref-1') return page([blank]);
        return page([reference], next: writes.length == 2 ? 'ref-1' : null);
      }
      writes.add(r);
      return writes.length == 1
          ? http.Response('', 502)
          : reply({'id': 'ref-2'});
    }, section: refs);
    await tap(tester, find.byTooltip('Add reference'));
    await tap(tester, find.text('Retry change'));
    expect(writes, hasLength(2));
    expect(jsonDecode(writes.first.body), {'action': 'CREATE'});
    expect(writes.first.body, writes.last.body);
    expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
    expect(
      writes.last.headers['Idempotency-Key'],
      writes.first.headers['Idempotency-Key'],
    );
    expect(find.byKey(const ValueKey('reference-name')), findsOneWidget);
    expect(find.text('Robin'), findsNothing);
    await tester.pageBack();
    await tester.pumpAndSettle();
    expect(
      tester.getTopLeft(find.text('Robin')).dy,
      lessThan(tester.getTopLeft(find.text('Untitled reference')).dy),
    );
  });

  testWidgets(
    'reference edit and lost removal restore the complete saved row',
    (tester) async {
      final writes = <http.Request>[];
      final edit = {...reference, 'phone': ' 011 123 ext. 8 '};
      final saved = {...edit, 'revision': '2026-12-19T12:00:01Z'};
      await open(tester, (r) async {
        if (r.method == 'GET') {
          return page([
            if (writes.isEmpty) reference else if (writes.length != 2) saved,
          ]);
        }
        writes.add(r);
        return http.Response('', writes.length == 2 ? 503 : 204);
      }, section: refs);
      await tap(tester, find.text('Robin'));
      await tester.enterText(
        find.byKey(const ValueKey('reference-phone')),
        edit['phone'],
      );
      await tap(tester, find.text('Save'));
      expect(jsonDecode(writes.single.body), {'action': 'SAVE', 'entry': edit});
      await tap(tester, referenceMenu);
      expect(find.text('Move up'), findsNothing);
      expect(find.text('Manage skills'), findsNothing);
      await tap(tester, find.text('Remove'));
      await tap(tester, find.text('Remove'));
      await tap(tester, find.text('Reload entries'));
      await tap(tester, find.text('Undo'));
      expect(writes, hasLength(3));
      expect(jsonDecode(writes[1].body), {'action': 'REMOVE', 'entry': saved});
      expect(jsonDecode(writes[2].body), {'action': 'RESTORE', 'entry': saved});
      expect(
        writes[1].headers['Idempotency-Key'],
        writes[2].headers['Idempotency-Key'],
      );
      expect(find.text('Robin'), findsOneWidget);
      expect(find.text('Undo'), findsNothing);
    },
  );

  testWidgets('stale reference save keeps a read-only copy after reload', (
    tester,
  ) async {
    var writes = 0;
    await open(tester, (r) async {
      if (r.method == 'GET') return page([reference]);
      writes++;
      return http.Response('', 409);
    }, section: refs);
    await tap(tester, find.text('Robin'));
    await tester.enterText(
      find.byKey(const ValueKey('reference-company')),
      'Unconfirmed company',
    );
    await tap(tester, find.text('Save'));
    expect(find.text('Retry change'), findsNothing);
    await tap(tester, find.text('Reload entries'));
    await tap(tester, find.text('Your last edit was not confirmed.'));
    expect(find.text('Unconfirmed company'), findsOneWidget);
    expect(find.text('Save'), findsNothing);
    expect(writes, 1);
  });

  testWidgets('references reject incomplete rows before showing contacts', (
    tester,
  ) async {
    final incomplete = {...reference}..remove('email');
    await open(tester, (_) async => page([incomplete]), section: refs);
    expect(find.text('Reload entries'), findsOneWidget);
    expect(referenceMenu, findsNothing);
    expect(find.text('Robin'), findsNothing);
  });

  for (final section in [
    EntrySection.certifications,
    EntrySection.publications,
  ]) {
    final first = resumeEntry(section, 'z');
    final second = resumeEntry(section, 'a');
    final menu = find.byTooltip('Manage ${section.label}');
    testWidgets(
      '${section.name} sends both complete orders and retries with the same key',
      (tester) async {
        final writes = <http.Request>[];
        await open(tester, (r) async {
          if (r.method == 'GET') {
            if (writes.length == 2) return page([second, first]);
            return r.url.queryParameters['after'] == 'z'
                ? page([second])
                : page([first], next: 'z');
          }
          writes.add(r);
          return http.Response('', writes.length == 1 ? 502 : 204);
        }, section: section);
        expect(find.textContaining('Hidden from resumes'), findsNWidgets(2));
        await tap(tester, menu.first);
        expect(find.text('Move up'), findsNothing);
        expect(find.text('Manage skills'), findsNothing);
        await tap(tester, find.text('Move down'));
        await tap(tester, find.text('Retry change'));
        expect(writes, hasLength(2));
        expect(writes.first.url.path, '/api/mobile/v1/profile/${section.name}');
        expect(writes.first.url.queryParameters, {'profileId': 'p1'});
        expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
        expect(
          writes.first.headers['Idempotency-Key'],
          writes.last.headers['Idempotency-Key'],
        );
        expect(writes.first.body, writes.last.body);
        expect(jsonDecode(writes.last.body), {
          'action': 'REORDER',
          'previousIds': ['z', 'a'],
          'ids': ['a', 'z'],
        });
        expect(
          tester.getTopLeft(find.byKey(const ValueKey('a'))).dy,
          lessThan(tester.getTopLeft(find.byKey(const ValueKey('z'))).dy),
        );
      },
    );

    testWidgets(
      '${section.name} saves visibility and recovers Undo after a lost reply',
      (tester) async {
        final writes = <http.Request>[];
        final saved = {
          ...first,
          'onResumes': true,
          'revision': '2026-12-19T12:00:01Z',
        };
        await open(tester, (r) async {
          if (r.method == 'GET') {
            return page([
              if (writes.isEmpty) first else if (writes.length != 2) saved,
            ]);
          }
          writes.add(r);
          return http.Response('', writes.length == 2 ? 502 : 204);
        }, section: section);
        await tap(tester, find.byKey(const ValueKey('z')));
        await tap(tester, find.byKey(const ValueKey('entry-onResumes')));
        await tap(tester, find.text('Save'));
        expect(jsonDecode(writes.single.body), {
          'action': 'SAVE',
          'entry': {...first, 'onResumes': true},
        });
        await tap(tester, menu);
        await tap(tester, find.text('Remove'));
        await tap(tester, find.text('Remove'));
        await tap(tester, find.text('Reload entries'));
        await tap(tester, find.text('Undo'));
        expect(writes, hasLength(3));
        expect(jsonDecode(writes[1].body), {
          'action': 'REMOVE',
          'entry': saved,
        });
        expect(jsonDecode(writes[2].body), {
          'action': 'RESTORE',
          'entry': saved,
        });
        expect(
          writes[1].headers['Idempotency-Key'],
          writes[2].headers['Idempotency-Key'],
        );
        expect(find.text('Undo'), findsNothing);
      },
    );
    testWidgets(
      '${section.name} reader sees hidden items without write controls',
      (tester) async {
        await open(
          tester,
          (_) async => page([first]),
          section: section,
          writable: false,
        );
        expect(menu, findsNothing);
        expect(find.byTooltip('Add ${section.label}'), findsNothing);
        await tap(tester, find.byKey(const ValueKey('z')));
        expect(find.text('Save'), findsNothing);
        expect(
          tester.widget<SwitchListTile>(find.byType(SwitchListTile)).onChanged,
          isNull,
        );
      },
    );
  }

  testWidgets('reject incomplete certification dates before showing controls', (
    tester,
  ) async {
    final row = resumeEntry(EntrySection.certifications, 'z')
      ..remove('expiryMonth');
    await open(
      tester,
      (_) async => page([row]),
      section: EntrySection.certifications,
    );
    expect(find.text('Reload entries'), findsOneWidget);
    expect(find.byTooltip('Manage certification'), findsNothing);
  });
  testWidgets('read-only education follows cursors and cannot edit', (
    tester,
  ) async {
    final requests = <http.Request>[];
    await open(
      tester,
      (r) async {
        requests.add(r);
        return requests.length == 1
            ? page([entry(false)], next: 'one')
            : page([
                {...entry(false, id: 'two'), 'degree': 'PhD'},
              ]);
      },
      project: false,
      writable: false,
    );
    expect(requests.length, 2);
    expect(requests.last.url.path, '/api/mobile/v1/profile/education');
    expect(requests.last.url.queryParameters, {
      'profileId': 'p1',
      'after': 'one',
    });
    expect(find.byTooltip('Add education entry'), findsNothing);
    expect(find.byTooltip('Manage education entry'), findsNothing);
    await tap(tester, find.text('PhD'));
    expect(find.text('Save'), findsNothing);
    expect(
      tester
          .widgetList<TextField>(find.byType(TextField))
          .every((w) => w.readOnly),
      isTrue,
    );
  });

  testWidgets('an incorrect profile prevents all writes', (tester) async {
    await open(tester, (_) async => page([entry(true)], profile: 'other'));
    expect(find.text('Edition'), findsNothing);
    expect(find.text('Reload entries'), findsOneWidget);
    expect(
      tester
          .widget<IconButton>(find.widgetWithIcon(IconButton, Icons.add))
          .onPressed,
      isNull,
    );
  });

  testWidgets(
    'create retries the original request then opens and saves the returned project',
    (tester) async {
      final writes = <http.Request>[];
      final blank = {
        ...entry(true, id: 'new'),
        'name': '',
        'bullets': '',
        'link': '',
        'skillIds': <String>[],
      };
      await open(tester, (r) async {
        if (r.method == 'GET') {
          return page([entry(true), if (writes.isNotEmpty) blank]);
        }
        writes.add(r);
        if (writes.length == 1) return http.Response('', 503);
        if (writes.length == 2) return reply({'id': 'new'});
        return http.Response('', 204);
      });
      await tap(tester, find.byTooltip('Add project'));
      expect(writes, hasLength(1));
      await tap(tester, find.text('Retry change'));
      expect(writes, hasLength(2));
      expect(writes.first.url.path, '/api/mobile/v1/profile/projects');
      expect(writes.first.url.queryParameters, {'profileId': 'p1'});
      expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        writes.last.headers['Idempotency-Key'],
        writes.first.headers['Idempotency-Key'],
      );
      expect(writes.last.body, writes.first.body);
      expect(jsonDecode(writes.first.body), {'action': 'CREATE'});
      await tester.enterText(find.byKey(const ValueKey('entry-name')), 'Atlas');
      await tester.pumpAndSettle();
      await tap(tester, find.text('Save'));
      expect(jsonDecode(writes.last.body), {
        'action': 'SAVE',
        'entry': {...blank, 'name': 'Atlas'},
      });
      expect(
        writes.last.headers['Idempotency-Key'],
        isNot(writes.first.headers['Idempotency-Key']),
      );
    },
  );

  testWidgets(
    'a stale education save keeps a copy after reload without overwriting the server',
    (tester) async {
      final writes = <http.Request>[];
      await open(tester, (r) async {
        if (r.method == 'GET') {
          return page([
            {...entry(false), if (writes.isNotEmpty) 'degree': 'Remote'},
          ]);
        }
        writes.add(r);
        return http.Response('', 409);
      }, project: false);
      await tap(tester, find.text('MA'));
      await tester.enterText(
        find.byKey(const ValueKey('entry-degree')),
        'Local edit',
      );
      await tester.pumpAndSettle();
      await tap(tester, find.text('Save'));
      expect(find.text('Retry change'), findsNothing);
      await tap(tester, find.text('Reload entries'));
      expect(find.text('Remote'), findsOneWidget);
      await tap(tester, find.text('Your last edit was not confirmed.'));
      expect(find.text('Local edit'), findsOneWidget);
      expect(find.text('Save'), findsNothing);
      expect(writes, hasLength(1));
    },
  );

  for (final project in [true, false]) {
    final label = project ? 'project' : 'education entry';
    testWidgets('$label removal requires confirmation and same-device Undo', (
      tester,
    ) async {
      final writes = <http.Request>[];
      await open(tester, (r) async {
        if (r.method == 'GET') {
          return page([if (writes.length != 1) entry(project)]);
        }
        writes.add(r);
        return http.Response('', 204);
      }, project: project);
      await tap(tester, find.byTooltip('Manage $label'));
      expect(find.text('Manage skills'), findsNothing);
      await tap(tester, find.text('Remove'));
      expect(writes, isEmpty);
      await tap(tester, find.text('Remove'));
      await tap(tester, find.text('Undo'));
      expect(writes, hasLength(2));
      expect(jsonDecode(writes.first.body), {
        'action': 'REMOVE',
        'entry': entry(project),
      });
      expect(jsonDecode(writes.last.body), {
        'action': 'RESTORE',
        'entry': entry(project),
      });
      expect(
        writes.last.headers['Idempotency-Key'],
        writes.first.headers['Idempotency-Key'],
      );
      expect(find.text('Undo'), findsNothing);
    });
  }

  testWidgets('skill picker uses the full original project on each write', (
    tester,
  ) async {
    final writes = <http.Request>[];
    final detached = {
      ...entry(true),
      'skillIds': <String>[],
      'revision': '2026-12-19T12:00:01Z',
    };
    await open(tester, (r) async {
      if (r.method == 'GET') {
        return page(
          [writes.isEmpty ? entry(true) : detached],
          skills: [
            {'id': 's1', 'name': 'Design'},
          ],
        );
      }
      writes.add(r);
      return http.Response('', 204);
    }, link: true);
    await tap(tester, find.byTooltip('Manage project'));
    await tap(tester, find.text('Manage skills'));
    await tap(tester, find.text('Design'));
    expect(jsonDecode(writes.single.body), {
      'action': 'LINK',
      'skillId': 's1',
      'attached': false,
      'entry': entry(true),
    });
    await tap(tester, find.byTooltip('Manage project'));
    await tap(tester, find.text('Manage skills'));
    await tester.enterText(find.byType(TextField), ' Print ');
    await tester.pumpAndSettle();
    await tap(tester, find.text('Add and link skill'));
    expect(jsonDecode(writes.last.body), {
      'action': 'ATTACH',
      'name': 'Print',
      'entry': detached,
    });
  });
}
