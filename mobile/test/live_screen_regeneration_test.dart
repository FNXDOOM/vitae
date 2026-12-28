import 'dart:async';
import 'dart:convert';

import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/data/live_dashboard.dart';
import 'package:vitae_mobile/design/tokens.dart';
import 'package:vitae_mobile/features/live_screen.dart';
import 'package:vitae_mobile/features/live_activity.dart';
import 'package:vitae_mobile/features/saved_mail.dart';
import 'package:vitae_mobile/features/application_delivery.dart';
import 'package:vitae_mobile/features/profile_skills.dart';
import 'package:flutter/material.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

const server = 'https://dossier.example';

http.Response reply(Object body, [int status = 200]) =>
    http.Response.bytes(utf8.encode(jsonEncode(body)), status);

Map<String, dynamic> applicationRow() => {
  'id': 'app-1',
  'profileId': 'p1',
  'company': 'Acme',
  'role': 'Designer',
  'status': 'DRAFT',
  'revision': '2026-12-19T12:00:00Z',
  'sentAt': null,
  'location': '',
  'mode': '',
  'postingUrl': '',
  'salary': '',
};

Map<String, dynamic> documentSummary() => {
  'id': 'doc-1',
  'kind': 'RESUME',
  'themeId': null,
  'writtenWith': 'model-1',
  'updatedAt': '2026-12-19T12:34:56.123Z',
  'revision': '2026-12-19T12:34:56.123Z',
  'versionCount': 0,
  'trimmedCount': 0,
};

Map<String, dynamic> regenerationRow(String status) => {
  'jobId': 'job-1',
  'status': status,
  'step': null,
  'error': null,
  'jobRevision': '2026-12-19T12:35:56.123Z',
  'retryable': false,
  'outcomeUnknown': false,
  'documentRevision': '2026-12-19T12:34:56.123Z',
  'currentLatestVersion': null,
  'outcome': status == 'DONE' ? 'rewritten' : null,
};

Widget liveApp(LiveApi Function(String server) apiFactory) {
  final controller = AppearanceController();
  final settings = controller.settings;
  const palette = DossierPalette.light();
  return MaterialApp(
    theme: buildDossierTheme(palette, settings),
    builder: (context, child) => DossierScope(
      palette: palette,
      settings: settings,
      controller: controller,
      child: child ?? const SizedBox.shrink(),
    ),
    home: LiveScreen(apiFactory: apiFactory),
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  testWidgets(
    'profile PDF archive requires confirmation and drops canceled responses',
    (tester) async {
      FlutterSecureStorage.setMockInitialValues({
        'dossier.device.v1': jsonEncode({'origin': server, 'token': 'token'}),
      });
      addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
      var requests = 0;
      final delayed = Completer<http.Response>();
      final client = MockClient((r) async {
        switch (r.url.path.split('/').last) {
          case 'session':
            return reply({
              'capabilities': {'pdf.archive': true},
            });
          case 'profiles':
            return reply({
              'items': [
                {'id': 'p1', 'name': 'Studio'},
              ],
            });
          case 'applications':
            return reply({'items': [], 'nextCursor': null});
          case 'documents.zip':
            expect(r.url.queryParameters, {'profileId': 'p1'});
            expect(r.headers['authorization'], 'Bearer token');
            expect(r.followRedirects, isFalse);
            requests++;
            if (requests == 1) return delayed.future;
            return reply({}, 409);
          default:
            return reply({}, 404);
        }
      });
      await tester.pumpWidget(liveApp((_) => LiveApi(server, client: client)));
      await tester.pumpAndSettle();
      for (var i = 0; i < 2; i++) {
        await tester.tap(find.byTooltip('Profile sections'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Export tailored PDFs'));
        await tester.pumpAndSettle();
        expect(requests, i);
        await tester.tap(find.text('Prepare ZIP'));
        await tester.pump(const Duration(milliseconds: 400));
        expect(requests, i + 1);
        if (i == 0) {
          await tester.tap(find.text('Cancel'));
          await tester.pumpAndSettle();
          delayed.complete(reply({}, 409));
          await tester.pumpAndSettle();
          expect(find.textContaining('changed during export'), findsNothing);
        } else {
          await tester.pumpAndSettle();
          expect(find.textContaining('changed during export'), findsOneWidget);
          await tester.tap(find.text('Cancel'));
          await tester.pumpAndSettle();
        }
      }
    },
  );
  for (final mode in ['writer', 'reader', 'conflict', 'legacy']) {
    testWidgets('live profile language menu: $mode', (tester) async {
      await tester.binding.setSurfaceSize(const Size(360, 780));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      FlutterSecureStorage.setMockInitialValues({
        'dossier.device.v1': jsonEncode({'origin': server, 'token': 'token'}),
      });
      addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
      final writes = <Json>[];
      final keys = <String>{};
      final rows = <Json>[
        {'id': 'lang-1', 'name': 'Dutch', 'level': 'B1'},
      ];
      var reads = 0;
      final client = MockClient((r) async {
        switch (r.url.path.split('/').last) {
          case 'session':
            return reply({
              'capabilities': {
                'profile.skills.read': true,
                if (mode != 'legacy') ...{
                  'profile.languages.read': true,
                  'profile.askedSkills.read': true,
                  'profile.target.read': true,
                  'profile.languages.change': mode != 'reader',
                  'profile.projects.read': true,
                  'profile.education.read': true,
                  'profile.certifications.read': true,
                  'profile.publications.read': true,
                  'profile.references.read': true,
                  'profile.customSections.read': true,
                  'profile.photo.read': true,
                  'profile.basics.read': true,
                },
              },
            });
          case 'profiles':
            return reply({
              'items': [
                {'id': 'p1', 'name': 'Studio'},
              ],
            });
          case 'applications':
            return reply({'items': [], 'nextCursor': null});
          case 'languages':
            expect(r.url.queryParameters, {'profileId': 'p1'});
            if (r.method == 'GET') {
              reads++;
              return reply({
                'profileId': 'p1',
                'revision': '$reads' * 64,
                'items': rows,
              });
            }
            final key = r.headers['Idempotency-Key']!;
            expect(keys.add(key), isTrue);
            final body = jsonDecode(r.body) as Json;
            expect(body['revision'], '$reads' * 64);
            expect(body['confirmShared'], isTrue);
            writes.add(body);
            if (mode == 'conflict') return reply({}, 409);
            if (body['action'] == 'ADD') {
              rows.add({
                'id': 'lang-2',
                'name': body['name'],
                'level': body['level'],
              });
            } else if (body['action'] == 'LEVEL') {
              rows.first['level'] = body['level'];
            } else {
              rows.removeLast();
            }
            return http.Response('', 204);
          default:
            return reply({}, 404);
        }
      });
      await tester.pumpWidget(liveApp((_) => LiveApi(server, client: client)));
      await tester.pumpAndSettle();
      Future<void> tap(Finder finder) async {
        await tester.tap(finder.last);
        await tester.pumpAndSettle();
      }

      if (mode == 'legacy') {
        expect(find.text('Skills'), findsOneWidget);
        expect(find.text('References'), findsNothing);
        expect(find.text('What employers ask for'), findsNothing);
        expect(find.text('Job preferences'), findsNothing);
        expect(find.byTooltip('Profile sections'), findsNothing);
        expect(reads, 0);
        return;
      }
      await tap(find.byTooltip('Profile sections'));
      for (final label in [
        'Profile basics',
        'Job preferences',
        'Resume photo',
        'Skills',
        'What employers ask for',
        'Projects',
        'Education',
        'Certifications',
        'Publications',
        'References',
        'Custom sections',
        'Languages',
      ]) {
        expect(find.text(label), findsOneWidget);
      }
      await tester.ensureVisible(find.text('Languages'));
      await tester.pumpAndSettle();
      await tap(find.text('Languages'));
      expect(find.text('Intermediate (B1)'), findsOneWidget);
      if (mode == 'reader') {
        expect(find.text('Add language'), findsNothing);
        expect(find.byTooltip('Edit Dutch'), findsNothing);
        return;
      }
      await tap(find.text('Add language'));
      await tap(find.text('Save for all'));
      expect(find.text('Choose a level.'), findsOneWidget);
      await tester.enterText(find.byType(TextFormField), ' German ');
      await tap(find.byType(DropdownButtonFormField<String>));
      await tap(find.text('Native'));
      expect(writes, isEmpty);
      await tap(find.text('Save for all'));
      expect(writes.single, {
        'action': 'ADD',
        'name': 'German',
        'level': 'NATIVE',
        'revision': '1' * 64,
        'confirmShared': true,
      });
      if (mode == 'conflict') {
        expect(
          find.textContaining('Languages changed elsewhere'),
          findsOneWidget,
        );
        await tap(find.text('Reload languages'));
        expect(writes, hasLength(1));
        expect(find.text('German'), findsNothing);
        return;
      }
      await tap(find.byTooltip('Edit Dutch'));
      await tap(find.text('Change level'));
      await tap(find.byType(DropdownButtonFormField<String>));
      await tap(find.text('Advanced (C1)'));
      await tap(find.text('Save for all'));
      expect(writes.last, {
        'action': 'LEVEL',
        'id': 'lang-1',
        'level': 'C1',
        'revision': '2' * 64,
        'confirmShared': true,
      });
      expect(find.text('Advanced (C1)'), findsOneWidget);
      for (final choice in ['Cancel', 'Remove from all']) {
        await tap(find.byTooltip('Edit German'));
        await tap(find.text('Remove language'));
        expect(writes, hasLength(2));
        await tap(find.text(choice));
      }
      expect(writes.last, {
        'action': 'REMOVE',
        'id': 'lang-2',
        'revision': '3' * 64,
        'confirmShared': true,
      });
      expect(find.text('German'), findsNothing);
    });
  }

  testWidgets('profile skills use explicit revisions and confirm removal', (
    tester,
  ) async {
    final writes = <String>[];
    final api = LiveApi(
      server,
      client: MockClient((r) async {
        expect(r.url.path, '/api/mobile/v1/profile/skills');
        expect(r.url.queryParameters['profileId'], 'p1');
        final revision = '${writes.length}' * 64;
        if (r.method == 'GET') {
          return reply({
            'profileId': 'p1',
            'revision': revision,
            'items': [
              if (writes.length == 1) {'name': 'Figma', 'group': 'Design'},
            ],
          });
        }
        final body = jsonDecode(r.body);
        expect(r.headers['Idempotency-Key'], isNotEmpty);
        expect(body['revision'], revision);
        expect(body['name'], 'Figma');
        if (writes.isEmpty) {
          expect(body['group'], 'Design');
        }
        writes.add(body['action']);
        return http.Response('', 204);
      }),
    );
    await tester.pumpWidget(
      MaterialApp(
        home: ProfileSkillsScreen(
          api: api,
          device: Device(Uri.parse(server), 'token'),
          profile: 'p1',
          name: 'Studio',
          writable: true,
        ),
      ),
    );
    await tester.pumpAndSettle();
    Future<void> tap(Finder finder) async {
      await tester.tap(finder);
      await tester.pumpAndSettle();
    }

    await tap(find.text('Add skill'));
    expect(find.text('Skill order'), findsNothing);
    await tester.enterText(find.byType(TextFormField).first, 'Figma');
    await tester.enterText(find.byType(TextFormField).last, 'Design');
    await tap(find.text('Save'));
    expect(find.text('Design'), findsOneWidget);
    for (final choice in ['Cancel', 'Remove']) {
      await tap(find.byTooltip('Edit Figma'));
      expect(find.text('Rename group'), findsNothing);
      await tap(find.text('Remove skill'));
      expect(writes, ['ADD']);
      await tap(find.text(choice));
    }
    expect(writes, ['ADD', 'REMOVE']);
    expect(find.text('Figma'), findsNothing);
  });
  for (final conflict in [false, true]) {
    testWidgets(
      'skill order saves original indices and reloads safely (conflict: $conflict)',
      (tester) async {
        final writes = <Object?>[];
        var manual = false;
        var names = ['Pen', 'Sketch', 'Figma'];
        final api = LiveApi(
          server,
          client: MockClient((r) async {
            expect(r.url.queryParameters['profileId'], 'p1');
            final orderPath = r.url.path.endsWith('/skills/order');
            if (r.method == 'GET') {
              return reply({
                'profileId': 'p1',
                'revision': (manual ? 'b' : 'a') * 64,
                if (orderPath) 'order': manual ? 'manual' : 'relevance',
                'items': [
                  for (final name in names) {'name': name, 'group': 'Tools'},
                ],
              });
            }
            expect(orderPath, isTrue);
            expect(r.headers['Idempotency-Key'], isNotEmpty);
            writes.add(jsonDecode(r.body));
            if (conflict) {
              return reply({
                'error': {'code': 'conflict', 'message': 'Changed'},
              }, 409);
            }
            manual = writes.length == 1;
            names = ['Figma', 'Pen', 'Sketch'];
            return http.Response('', 204);
          }),
        );
        await tester.pumpWidget(
          MaterialApp(
            home: ProfileSkillsScreen(
              api: api,
              device: Device(Uri.parse(server), 'token'),
              profile: 'p1',
              name: 'Studio',
              writable: true,
              canOrder: true,
            ),
          ),
        );
        await tester.pumpAndSettle();
        Future<void> tap(Finder finder) async {
          await tester.tap(finder);
          await tester.pumpAndSettle();
        }

        await tap(find.text('Skill order'));
        await tap(find.byTooltip('Move Figma'));
        await tap(find.text('Move to top'));
        expect(
          tester.getTopLeft(find.text('Figma')).dy,
          lessThan(tester.getTopLeft(find.text('Pen')).dy),
        );
        expect(writes, isEmpty);
        await tap(find.text('Save'));
        expect(writes, [
          {
            'revision': 'a' * 64,
            'order': 'manual',
            'positions': [2, 0, 1],
          },
        ]);
        if (conflict) {
          expect(
            find.textContaining('Skills changed elsewhere'),
            findsOneWidget,
          );
          await tap(find.text('Reload saved order'));
          expect(writes, hasLength(1));
          expect(
            tester.getTopLeft(find.text('Pen')).dy,
            lessThan(tester.getTopLeft(find.text('Figma')).dy),
          );
        } else {
          await tap(find.text('Skill order'));
          await tap(find.text('Most relevant first'));
          await tap(find.text('Save'));
          expect(writes.last, {'revision': 'b' * 64, 'order': 'relevance'});
          expect(
            tester.getTopLeft(find.text('Figma')).dy,
            lessThan(tester.getTopLeft(find.text('Pen')).dy),
          );
        }
      },
    );
  }
  testWidgets('renaming a skill group requires confirmation before merging', (
    tester,
  ) async {
    final writes = <Object?>[];
    final api = LiveApi(
      server,
      client: MockClient((request) async {
        if (request.method == 'GET') {
          return reply({
            'profileId': 'p1',
            'revision': (writes.isEmpty ? 'a' : 'b') * 64,
            'items': [
              for (final name in ['Sketch', 'Figma'])
                {'name': name, 'group': writes.isEmpty ? 'Tools' : 'Design'},
              {'name': 'Drawing', 'group': 'Design'},
              {'name': 'Research', 'group': ''},
            ],
          });
        }
        expect(request.url.queryParameters['profileId'], 'p1');
        expect(request.headers['Idempotency-Key'], isNotEmpty);
        writes.add(jsonDecode(request.body));
        return http.Response('', 204);
      }),
    );
    await tester.pumpWidget(
      MaterialApp(
        home: ProfileSkillsScreen(
          api: api,
          device: Device(Uri.parse(server), 'token'),
          profile: 'p1',
          name: 'Studio',
          writable: true,
          canRenameGroup: true,
        ),
      ),
    );
    await tester.pumpAndSettle();
    Future<void> tap(Finder finder) async {
      await tester.tap(finder);
      await tester.pumpAndSettle();
    }

    await tap(find.byTooltip('Edit Research'));
    expect(find.text('Rename group'), findsNothing);
    await tap(find.text('Change group'));
    await tap(find.text('Cancel'));
    for (final choice in ['Cancel', 'Merge']) {
      await tap(find.byTooltip('Edit Sketch'));
      await tap(find.text('Rename group'));
      expect(find.textContaining('2 skills in Studio'), findsOneWidget);
      await tester.enterText(find.byType(TextFormField), ' ');
      await tap(find.text('Rename'));
      expect(find.text('Give the group a name.'), findsOneWidget);
      await tester.enterText(find.byType(TextFormField), ' Design ');
      await tap(find.text('Rename'));
      expect(find.text('Merge groups?'), findsOneWidget);
      expect(writes, isEmpty);
      await tap(find.text(choice));
    }
    expect(writes, [
      {
        'action': 'RENAME_GROUP',
        'fromGroup': 'Tools',
        'group': 'Design',
        'revision': 'a' * 64,
      },
    ]);
    expect(find.text('Design'), findsNWidgets(3));
  });
  for (final initial in [true, false]) {
    testWidgets(
      'Gmail requires confirmation and restores only status after response loss (initial: $initial)',
      (tester) async {
        FlutterSecureStorage.setMockInitialValues({});
        addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
        final device = Device(Uri.parse(server), 'token');
        final receipt = 'a' * 64, proof = '1900000000000.${'b' * 64}';
        final kind = initial ? 'application' : 'follow-up';
        int sends = 0, checks = 0, refreshes = 0;
        final api = LiveApi(
          server,
          client: MockClient((r) async {
            expect(r.url.queryParameters['profileId'], 'p1');
            if (r.method == 'GET') {
              expect(r.url.path.endsWith('/gmail/delivery/$receipt'), isTrue);
              checks++;
              return reply({'status': 'SENT'});
            }
            expect(
              r.url.path,
              '/api/mobile/v1/applications/app-1/gmail/delivery',
            );
            final body = jsonDecode(r.body);
            expect(body['kind'], kind);
            if (body['confirmation'] != null) {
              expect(body['confirmation'], proof);
              sends++;
              return reply({}, 502);
            }
            return reply({
              'account': 'me@example.test',
              'to': 'team@example.test',
              'subject': 'Designer',
              'body': 'Dear team',
              'attachments': [if (initial) 'resume.pdf'],
              'confirmation': proof,
              'receipt': receipt,
            });
          }),
        );
        Future<void> open() async {
          await tester.pumpWidget(
            MaterialApp(
              home: Scaffold(
                body: ApplicationDelivery(
                  api: api,
                  device: device,
                  profile: 'p1',
                  application: 'app-1',
                  initial: initial,
                  current: () => true,
                  refresh: () async {
                    refreshes++;
                  },
                ),
              ),
            ),
          );
          await tester.pumpAndSettle();
        }

        Future<void> tap(String text) async {
          await tester.tap(find.text(text));
          await tester.pumpAndSettle();
        }

        final label = initial
            ? 'Review application email'
            : 'Review saved follow-up';
        await open();
        await tap(label);
        expect(find.textContaining('team@example.test'), findsOneWidget);
        if (initial) expect(find.textContaining('resume.pdf'), findsOneWidget);
        await tap('Cancel');
        expect(sends, 0);
        await tap(label);
        await tap('Send with Gmail');
        expect(sends, 1);
        await tester.pumpWidget(const SizedBox.shrink());
        await open();
        expect(checks, 0);
        expect(find.text(label), findsNothing);
        await tap('Check $kind delivery');
        expect([checks, sends, refreshes], [1, 1, 1]);
      },
    );
  }
  testWidgets(
    'unlinked mail needs confirmation and scoped target before linking',
    (tester) async {
      final writes = <http.Request>[];
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          expect(r.url.queryParameters['profileId'], 'p1');
          if (r.url.path.endsWith('/applications')) {
            return reply({
              'items': [applicationRow()],
              'nextCursor': null,
            });
          }
          expect(r.url.path, '/api/mobile/v1/inbox/messages');
          if (r.method == 'POST') {
            writes.add(r);
            return http.Response('', 204);
          }
          return reply({
            'profileId': 'p1',
            'items': [
              if (r.url.queryParameters['view'] == 'unlinked' && writes.isEmpty)
                {
                  'id': 'mail1',
                  'revision': 'r1',
                  'from': 'test@example.org',
                  'subject': 'Interview',
                  'body': 'Saved content',
                  'sentAt': applicationRow()['revision'],
                  'handled': false,
                },
            ],
          });
        }),
      );
      final device = Device(Uri.parse(server), 'token');
      final apps = await api.applications(device, 'p1');
      await tester.pumpWidget(
        MaterialApp(
          home: SavedMail(
            api: api,
            device: device,
            profile: 'p1',
            applications: apps,
          ),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(String text) async {
        await tester.tap(find.text(text).last);
        await tester.pumpAndSettle();
      }

      await tap('Unlinked mail');
      await tap('Interview');
      expect(find.text('Saved content'), findsOneWidget);
      await tap('Not job-related');
      await tap('Cancel');
      expect(writes, isEmpty);
      await tap('Application');
      await tap('Acme · Designer');
      await tap('Link thread');
      expect(writes, isEmpty);
      await tap('Confirm');
      expect(jsonDecode(writes.single.body), {
        'id': 'mail1',
        'action': 'LINK',
        'revision': 'r1',
        'applicationId': 'app-1',
        'applicationRevision': applicationRow()['revision'],
      });
      expect(writes.single.headers['Idempotency-Key'], isNotEmpty);
      expect(find.text('No saved messages here.'), findsOneWidget);
    },
  );

  for (final sent in [false, true]) {
    testWidgets(
      'edit tracking details preserves raw role and retries only changed fields (sent: $sent)',
      (tester) async {
        await tester.binding.setSurfaceSize(const Size(360, 740));
        addTearDown(() => tester.binding.setSurfaceSize(null));
        FlutterSecureStorage.setMockInitialValues({
          'dossier.device.v1': jsonEncode({'origin': server, 'token': 'token'}),
        });
        addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
        final writes = <http.Request>[];
        final client = MockClient((r) async {
          switch (r.url.path.split('/').last) {
            case 'session':
              return reply({
                'capabilities': {'applications.edit': true},
              });
            case 'profiles':
              return reply({
                'items': [
                  {'id': 'p1', 'name': 'Profile'},
                ],
              });
            case 'applications':
              return reply({
                'items': [
                  {
                    ...applicationRow(),
                    'title': 'Custom title',
                    'role': '',
                    'deadline': writes.length >= 2 ? null : '2028-02-29',
                    'mode': writes.length >= 2 ? 'Hybrid' : 'Remote',
                    if (sent) ...{
                      'sentAt': applicationRow()['revision'],
                      'status': 'SENT',
                    },
                  },
                ],
                'nextCursor': null,
              });
            case 'details':
              expect(r.url.queryParameters['profileId'], 'p1');
              expect(r.method, 'POST');
              writes.add(r);
              if (writes.length > 2) return reply({}, 409);
              return writes.length == 1
                  ? reply({}, 502)
                  : http.Response('', 204);
            default:
              return reply({}, 404);
          }
        });
        await tester.pumpWidget(
          liveApp((_) => LiveApi(server, client: client)),
        );
        await tester.pumpAndSettle();
        Future<void> tap(Finder finder) async {
          await tester.ensureVisible(finder);
          await tester.tap(finder);
          await tester.pumpAndSettle();
        }

        await tap(find.text('List'));
        await tap(find.text('Acme'));
        await tap(find.text('Edit details'));
        Finder field(String key) => find.byKey(ValueKey('details-$key'));
        expect(tester.widget<TextFormField>(field('role')).initialValue, '');
        for (final name in ['company', 'location']) {
          expect(
            tester
                .widget<TextField>(
                  find.descendant(
                    of: field(name),
                    matching: find.byType(TextField),
                  ),
                )
                .readOnly,
            sent,
          );
        }
        await tester.enterText(field('mode'), 'Hybrid');
        await tester.pumpAndSettle();
        await tap(find.byTooltip('Clear deadline'));
        await tap(find.text('Save details'));
        expect(jsonDecode(writes.single.body), {
          'revision': applicationRow()['revision'],
          'changes': {'mode': 'Hybrid', 'deadline': ''},
        });
        await tap(find.text('Retry save'));
        expect(writes.last.body, writes.first.body);
        expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
        expect(
          writes.last.headers['Idempotency-Key'],
          writes.first.headers['Idempotency-Key'],
        );
        expect(find.text('Save details'), findsNothing);
        await tap(find.text('Acme'));
        await tap(find.text('Edit details'));
        expect(
          tester.widget<TextFormField>(field('mode')).initialValue,
          'Hybrid',
        );
        await tester.enterText(field('mode'), 'Keep this text');
        await tester.pumpAndSettle();
        await tap(find.text('Save details'));
        expect(find.textContaining('Edit rejected'), findsOneWidget);
        expect(find.text('Keep this text'), findsOneWidget);
        expect(find.text('Retry save'), findsNothing);
      },
    );
  }

  testWidgets('saved match counts partial coverage and scopes mark and undo', (
    tester,
  ) async {
    final writes = <http.Request>[];
    final revision = applicationRow()['revision'];
    final client = MockClient((r) async {
      expect(r.url.queryParameters['profileId'], 'p1');
      if (r.method == 'POST') {
        writes.add(r);
        if (writes.length == 1) return reply({}, 502);
        return http.Response('', 204);
      }
      return reply({
        'profileId': 'p1',
        'applicationId': 'app-1',
        'revision': revision,
        'notes': [],
        'rounds': [],
        'events': [],
        'match': [
          {'requirement': 'Design', 'result': 'covered', 'note': 'At Studio'},
          {'requirement': 'Editing', 'result': 'partial'},
          {
            'requirement': '日本語',
            'result': 'gap',
            'mustHave': true,
            'addable': 'Japanese',
            if (writes.length == 2) 'knownGapId': 'gap-1',
          },
        ],
        'skillRoles': [
          {'handle': 'role-handle', 'label': 'Editor at Studio'},
        ],
      });
    });
    await tester.pumpWidget(
      MaterialApp(
        home: LiveActivity(
          api: LiveApi(server, client: client),
          device: Device(Uri.parse(server), 'token'),
          profile: 'p1',
          app: 'app-1',
          canChange: true,
        ),
      ),
    );
    await tester.pumpAndSettle();
    Future<void> tap(String label) async {
      await tester.ensureVisible(find.text(label));
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
    }

    await tap('2 of 3 requirements covered');
    expect(find.text('At Studio'), findsOneWidget);
    await tap('I don’t have this');
    expect(writes, hasLength(1));
    await tap('Retry save');
    expect(writes.first.body, writes.last.body);
    expect(
      writes.first.headers['Idempotency-Key'],
      writes.last.headers['Idempotency-Key'],
    );
    expect(jsonDecode(writes.last.body)['kind'], 'MARK_GAP');
    await tap('Undo');
    expect(jsonDecode(writes.last.body), {
      'kind': 'FORGET_GAP',
      'revision': revision,
      'id': 'gap-1',
      'text': '日本語',
    });
    expect(find.text('I don’t have this'), findsOneWidget);
    await tap('Add Japanese to profile');
    await tap('Cancel');
    expect(writes, hasLength(3));
    await tap('Add Japanese to profile');
    await tap('Skills only');
    await tester.tap(find.text('Editor at Studio').last);
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextFormField), 'Translated copy');
    await tester.pumpAndSettle();
    await tap('Add to profile');
    expect(jsonDecode(writes.last.body), {
      'kind': 'ADD_SKILL',
      'revision': revision,
      'text': '日本語',
      'skill': {
        'index': 2,
        'name': 'Japanese',
        'role': 'role-handle',
        'evidence': 'Translated copy',
      },
    });
    await tester.pumpWidget(
      MaterialApp(
        home: LiveActivity(
          api: LiveApi(server, client: client),
          device: Device(Uri.parse(server), 'token'),
          profile: 'p1',
          app: 'app-1',
          canChange: false,
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('At Studio'), findsOneWidget);
    expect(find.text('I don’t have this'), findsNothing);
    expect(find.text('Undo'), findsNothing);
    expect(find.text('Add Japanese to profile'), findsNothing);
  });

  testWidgets('offer dates stay civil and a conflict keeps entered terms', (
    tester,
  ) async {
    final revision = applicationRow()['revision'];
    final requests = <http.Request>[];
    final client = MockClient((r) async {
      if (r.method == 'POST') {
        requests.add(r);
        return reply({}, 409);
      }
      return reply({
        'profileId': 'p1',
        'applicationId': 'app-1',
        'revision': revision,
        'notes': [],
        'events': [],
        'rounds': [],
        'offer': {
          'postedSalary': 'Posted',
          'id': 'o1',
          'revision': revision,
          'terms': {
            'salary': 'Original',
            'office': 'London',
            'holidays': '25 days',
            'startDate': '2028-02-29',
            'decideBy': '2027-01-01',
          },
        },
      });
    });
    await tester.pumpWidget(
      MaterialApp(
        home: LiveActivity(
          api: LiveApi(server, client: client),
          device: Device(Uri.parse(server), 'token'),
          profile: 'p1',
          app: 'app-1',
          canChange: true,
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Edit offer'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextFormField).first, 'Updated');
    await tester.tap(find.byTooltip('Clear start date'));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.text('Save offer'));
    await tester.tap(find.text('Save offer'));
    await tester.pumpAndSettle();
    final body = jsonDecode(requests.single.body);
    expect(body['kind'], 'OFFER');
    expect(body['itemRevision'], revision);
    expect(body['offer']['startDate'], '');
    expect(body['offer']['decideBy'], '2027-01-01');
    expect(find.text('Updated'), findsOneWidget);
    expect(find.textContaining('rejected'), findsOneWidget);
  });

  for (final writable in [false, true]) {
    testWidgets(
      'agent review isolates pending drafts and confirms actions (write: $writable)',
      (tester) async {
        await tester.binding.setSurfaceSize(const Size(360, 780));
        addTearDown(() => tester.binding.setSurfaceSize(null));
        FlutterSecureStorage.setMockInitialValues({
          'dossier.device.v1': jsonEncode({'origin': server, 'token': 'token'}),
        });
        addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
        final writes = <String>[];
        final attempts = <(String?, String)>[];
        final revision = applicationRow()['revision'];
        var preparations = 0;
        final client = MockClient((r) async {
          switch (r.url.path.split('/').last) {
            case 'session':
              return reply({
                'capabilities': {
                  'agentDrafts.read': true,
                  'agentDrafts.documents': true,
                  'agentDrafts.decide': writable,
                  if (!writable) 'agentDrafts.web': false,
                  'agentDrafts.prepare': writable,
                },
              });
            case 'profiles':
              return reply({
                'items': [
                  {'id': 'p1', 'name': 'Profile'},
                ],
              });
            case 'applications':
              return reply({
                'items': [if (writes.contains('approve')) applicationRow()],
                'nextCursor': null,
              });
            case 'agent-candidates':
              expect(r.url.queryParameters['profileId'], 'p1');
              return reply({
                'profileId': 'p1',
                'items': [
                  {
                    'candidateId': 'post-2',
                    'revision': revision,
                    'company': 'Studio',
                    'title': 'Editor',
                    'score': 83,
                    'excerpt': 'Edit books',
                    'pending': preparations > 0,
                  },
                ],
                'nextCursor': null,
              });
            case 'prepare':
              expect(
                r.url.path.endsWith('/agent-candidates/post-2/prepare'),
                isTrue,
              );
              expect(r.url.queryParameters['profileId'], 'p1');
              expect(r.headers['Idempotency-Key'], isNotEmpty);
              expect(jsonDecode(r.body), {'revision': revision});
              preparations++;
              return http.Response('', 204);
            case 'agent-drafts':
              expect(r.url.queryParameters['profileId'], 'p1');
              return reply({
                'profileId': 'p1',
                'items': [
                  if (writes.isEmpty)
                    {
                      'candidateId': 'candidate-1',
                      'applicationId': 'app-1',
                      'revision': revision,
                      'applicationRevision': revision,
                      'title': 'Designer',
                      'company': 'Acme',
                      'place': 'London',
                      'source': 'Board',
                      'excerpt': 'Design books',
                      'documents': 2,
                    },
                ],
                'nextCursor': null,
              });
            case 'documents':
              expect(r.method, 'GET');
              expect(
                r.url.path.endsWith('/agent-drafts/candidate-1/documents'),
                isTrue,
              );
              return reply({
                'profileId': 'p1',
                'candidateId': 'candidate-1',
                'applicationId': 'app-1',
                'revision': revision,
                'applicationRevision': revision,
                'documents': {
                  'RESUME': [
                    {
                      'id': 'summary',
                      'label': 'Summary',
                      'text': 'Book designer',
                      'unverified': ['Awards'],
                    },
                  ],
                  'EMAIL': [
                    {'id': 'body', 'label': 'Body', 'text': 'Dear team'},
                  ],
                },
              });
            case 'candidate-1':
              expect(r.method, 'POST');
              expect(r.url.queryParameters['profileId'], 'p1');
              expect(r.headers['Idempotency-Key'], isNotEmpty);
              final body = jsonDecode(r.body);
              expect(body['applicationRevision'], revision);
              expect(body['revision'], revision);
              expect(body['applicationId'], 'app-1');
              attempts.add((r.headers['Idempotency-Key'], r.body));
              if (attempts.length == 1) return http.Response('', 408);
              if (attempts.length == 2) return http.Response('', 429);
              writes.add(body['decision']);
              return http.Response('', 204);
            default:
              return reply({}, 404);
          }
        });
        await tester.pumpWidget(
          liveApp((_) => LiveApi(server, client: client)),
        );
        await tester.pumpAndSettle();
        Future<void> tap(String label) async {
          await tester.ensureVisible(find.text(label));
          await tester.tap(find.text(label));
          await tester.pumpAndSettle();
        }

        expect(find.text('Acme'), findsNothing);
        await tap('Agent drafts');
        if (writable) {
          await tap('Candidates');
          await tap('Prepare draft');
          await tap('Cancel');
          expect(preparations, 0);
          await tap('Prepare draft');
          await tap('Prepare with AI');
          expect(preparations, 1);
          await tester.tap(find.byTooltip('Refresh drafts'));
          await tester.pumpAndSettle();
          expect(find.text('Prepare draft'), findsNothing);
          expect(find.textContaining('Preparation pending'), findsOneWidget);
          expect(preparations, 1);
          await tap('Drafts');
        } else {
          expect(find.text('Candidates'), findsNothing);
        }
        expect(find.text('Design books'), findsOneWidget);
        expect(
          find.text('Review on the web'),
          writable ? findsOneWidget : findsNothing,
        );
        await tap('Read documents');
        expect(find.text('Book designer'), findsOneWidget);
        expect(find.text('Verify: Awards'), findsOneWidget);
        expect(find.text('Dear team'), findsOneWidget);
        await tester.tap(find.byType(CloseButton).last);
        await tester.pumpAndSettle();
        expect(writes, isEmpty);
        if (!writable) {
          expect(find.text('Approve'), findsNothing);
          expect(find.text('Dismiss'), findsNothing);
          return;
        }
        await tap('Dismiss');
        expect(find.textContaining('permanently'), findsOneWidget);
        await tap('Cancel');
        await tap('Approve');
        expect(writes, isEmpty);
        await tap('Add to Track');
        expect(find.text('Dismiss'), findsNothing);
        await tap('Retry approval');
        expect(attempts, hasLength(2));
        expect(find.text('Retry approval'), findsOneWidget);
        await tester.tap(find.byTooltip('Close agent drafts'));
        await tester.pumpAndSettle();
        await tap('Agent drafts');
        await tap('Approve');
        await tap('Add to Track');
        expect(attempts, hasLength(3));
        expect(attempts.toSet(), hasLength(1));
        expect(writes, ['approve']);
        expect(find.text('No drafts awaiting review'), findsOneWidget);
        await tester.tap(find.byTooltip('Close agent drafts'));
        await tester.pumpAndSettle();
        await tap('List');
        expect(find.text('Acme'), findsOneWidget);
      },
    );
  }

  testWidgets(
    'activity retries the original note and preserves conflicting round notes',
    (tester) async {
      FlutterSecureStorage.setMockInitialValues({
        'dossier.device.v1': jsonEncode({'origin': server, 'token': 'token'}),
      });
      addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
      final attempts = <http.Request>[];
      final revision = applicationRow()['revision'];
      final client = MockClient((request) async {
        switch (request.url.path.split('/').last) {
          case 'session':
            return reply({
              'capabilities': {'activity.read': true, 'activity.change': true},
            });
          case 'profiles':
            return reply({
              'items': [
                {'id': 'p1', 'name': 'Profile'},
              ],
            });
          case 'applications':
            return reply({
              'items': [applicationRow()],
              'nextCursor': null,
            });
          case 'activity':
            expect(request.url.queryParameters['profileId'], 'p1');
            if (request.method == 'POST') {
              if (jsonDecode(request.body)['kind'] == 'NEXT_ROUND') {
                expect(jsonDecode(request.body)['id'], 'r1');
                expect(jsonDecode(request.body)['itemRevision'], revision);
                expect(
                  jsonDecode(request.body)['details']['place'],
                  'Studio 2',
                );
                expect(jsonDecode(request.body)['text'], '');
              }
              attempts.add(request);
              if (attempts.length == 1) return reply({}, 502);
              if (attempts.length == 2) return http.Response('', 204);
              return reply({}, 409);
            }
            return reply({
              'profileId': 'p1',
              'applicationId': 'app-1',
              'revision': revision,
              'notes': [
                if (attempts.length >= 2)
                  {
                    'id': 'n1',
                    'text': 'Remember this',
                    'created': revision,
                    'revision': revision,
                  },
              ],
              if (attempts.isEmpty) 'nextRound': 2,
              'rounds': [
                {
                  'id': 'r1',
                  'round': 1,
                  'at': revision,
                  'place': 'Studio',
                  'people': '',
                  'text': 'Original',
                  'revision': revision,
                },
              ],
              'events': [
                {'from': 'DRAFT', 'to': 'SENT', 'at': revision},
              ],
            });
          default:
            return reply({}, 404);
        }
      });
      await tester.pumpWidget(liveApp((_) => LiveApi(server, client: client)));
      await tester.pumpAndSettle();
      Future<void> tap(String label) async {
        await tester.ensureVisible(find.text(label));
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      await tap('List');
      await tap('Acme');
      await tap('Notes, interviews and history');
      expect(find.text('DRAFT → SENT'), findsOneWidget);
      await tap('Add the next round');
      expect(find.text('Round 2'), findsOneWidget);
      await tester.enterText(find.byType(TextFormField).first, 'Studio 2');
      await tester.pump();
      await tap('Create round');
      expect(jsonDecode(attempts.single.body)['kind'], 'NEXT_ROUND');
      await tap('Retry save');
      expect(attempts.first.body, attempts.last.body);
      expect(
        attempts.first.headers['Idempotency-Key'],
        attempts.last.headers['Idempotency-Key'],
      );
      expect(find.text('Add the next round'), findsNothing);
      attempts.clear();
      await tap('Add private note');
      await tester.enterText(find.byType(TextFormField), 'Remember this');
      await tester.pump();
      await tap('Save note');
      expect(attempts, hasLength(1));
      await tap('Retry save');
      expect(attempts[0].headers['Idempotency-Key'], isNotEmpty);
      expect(
        attempts[0].headers['Idempotency-Key'],
        attempts[1].headers['Idempotency-Key'],
      );
      expect(attempts[0].body, attempts[1].body);
      expect(find.text('Remember this'), findsOneWidget);
      await tap('Edit interview details');
      await tester.enterText(find.byType(TextFormField).at(2), '45');
      await tester.enterText(find.byType(TextFormField).last, 'Keep this edit');
      await tester.pump();
      await tap('Save round');
      expect(jsonDecode(attempts.last.body)['details']['minutes'], 45);
      expect(jsonDecode(attempts.last.body)['itemRevision'], revision);
      expect(find.textContaining('This edit was rejected'), findsOneWidget);
      expect(find.text('Keep this edit'), findsOneWidget);
      expect(find.text('45'), findsOneWidget);
      expect(find.text('Studio'), findsOneWidget);
      expect(attempts, hasLength(3));
    },
  );

  test(
    'calendar navigation uses civil days across DST and year boundaries',
    () {
      for (final date in [
        DateTime(2026, 3, 8),
        DateTime(2026, 11, 1),
        DateTime(2026, 12, 31),
      ]) {
        final next = calendarDay(date, 7);
        expect(next.weekday, date.weekday);
        expect(next.hour, 0);
        expect(calendarDay(next, -7), date);
      }
      expect(calendarDay(DateTime(2026, 12, 31), 1), DateTime(2027));
    },
  );

  testWidgets(
    'paired Today, Week, Inbox and Find share a scoped application list',
    (tester) async {
      await tester.binding.setSurfaceSize(const Size(360, 780));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      FlutterSecureStorage.setMockInitialValues({
        'dossier.device.v1': jsonEncode({'origin': server, 'token': 'token'}),
      });
      addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
      final day = DateTime.now();
      final tomorrow = calendarDay(day, 1).add(const Duration(hours: 14));
      const totals = {'sent': 8, 'heardBack': 4, 'interviews': 2, 'offers': 1};
      final writes = <String>[];
      String? searchKey;
      String? nextKey;
      var pageAttempts = 0;
      var scoreChecks = 0;
      final client = MockClient((r) async {
        final path = r.url.path.split('/').last;
        if (r.method == 'POST') writes.add(path);
        switch (path) {
          case 'session':
            return reply({
              'capabilities': {
                'dashboard.read': true,
                'inbox.read': true,
                'gmail.read': true,
                'positions.read': true,
                'positions.change': true,
                'positions.score': true,
                'positions.search': true,
                'positions.searchMore': true,
                'applications.create': true,
              },
            });
          case 'profiles':
            return reply({
              'items': [
                {'id': 'p1', 'name': 'Profile'},
              ],
            });
          case 'applications':
            if (r.method == 'POST') {
              final data = jsonDecode(r.body);
              expect(data['profileId'], 'p1');
              expect(data['positionId'], 'job-1');
              expect(data['positionRevision'], '2026-12-19T12:00:00Z');
              expect(r.headers['Idempotency-Key'], isNotEmpty);
              return reply({
                ...applicationRow(),
                'company': 'Studio',
                'id': 'new',
              }, 201);
            }
            return reply({
              'items': [
                {
                  ...applicationRow(),
                  'deadline': day.toIso8601String().split('T').first,
                },
                {
                  ...applicationRow(),
                  'id': 'second',
                  'company': 'Tomorrow Co',
                  'status': 'INTERVIEW',
                  'nextInterviewAt': tomorrow.toUtc().toIso8601String(),
                },
              ],
              'nextCursor': null,
            });
          case 'dashboard':
            return reply({
              'profileId': 'p1',
              'all': totals,
              '30d': totals,
              '90d': totals,
              'priorities': [
                {'id': 'app-1', 'action': 'SEND'},
              ],
            });
          case 'inbox':
            return reply({
              'items': [
                {
                  'applicationId': 'app-1',
                  'sentAt': day.toUtc().toIso8601String(),
                  'subject': 'Interview invitation',
                },
                {
                  'applicationId': 'second',
                  'sentAt': day.toUtc().toIso8601String(),
                  'subject': 'Confirm tomorrow',
                },
                {
                  'applicationId': 'other',
                  'sentAt': day.toUtc().toIso8601String(),
                  'subject': 'Outside this profile',
                },
              ],
            });
          case 'search':
            expect(r.url.queryParameters['profileId'], 'p1');
            if (r.method == 'POST') {
              if (searchKey != null) {
                expect(jsonDecode(r.body), {'previousRequestKey': searchKey});
                nextKey ??= r.headers['Idempotency-Key'];
                expect(nextKey, isNot(searchKey));
                expect(r.headers['Idempotency-Key'], nextKey);
                if (++pageAttempts == 1) return reply({}, 503);
                return reply({'status': 'DONE', 'found': 5});
              }
              searchKey = r.headers['Idempotency-Key'];
              expect(searchKey, isNotEmpty);
              expect(jsonDecode(r.body), {
                'keywords': 'Editor',
                'country': 'de',
                'place': '',
                'remoteOnly': false,
              });
              return reply({}, 503);
            }
            if (nextKey != null) {
              expect(r.headers['Idempotency-Key'], nextKey);
              return reply({}, 404);
            }
            expect(r.headers['Idempotency-Key'], searchKey);
            return reply({'status': 'DONE', 'found': 3, 'more': true});
          case 'score':
            expect(r.url.queryParameters['profileId'], 'p1');
            expect(r.url.path.endsWith('/positions/job-1/score'), isTrue);
            if (r.method == 'POST') {
              expect(r.headers['Idempotency-Key'], isNotEmpty);
              expect(jsonDecode(r.body), {'revision': '2026-12-19T12:00:00Z'});
              return reply({'status': 'QUEUED', 'score': null});
            }
            scoreChecks++;
            return reply({'status': 'DONE', 'score': 72});
          case 'positions':
            expect(r.url.queryParameters['profileId'], 'p1');
            final saved = r.url.queryParameters['saved'] == 'true';
            return reply({
              'items': [
                if (writes.contains('save') == saved)
                  {
                    'id': 'job-1',
                    'company': 'Studio',
                    'title': 'Book editor',
                    'source': 'Board',
                    'salary': '',
                    'location': 'Berlin',
                    'description': 'Books',
                    'url': 'https://example.org/job',
                    'complete': true,
                    'remote': true,
                    'score': null,
                    'revision': '2026-12-19T12:00:00Z',
                  },
              ],
              'nextCursor': null,
            });
          case 'save':
            return http.Response('', 204);
          default:
            return reply({}, 404);
        }
      });
      await tester.pumpWidget(liveApp((_) => LiveApi(server, client: client)));
      await tester.pumpAndSettle();
      Future<void> tap(String text) async {
        final finder = find.text(text).last;
        await tester.ensureVisible(finder);
        await tester.tap(finder);
        await tester.pumpAndSettle();
      }

      await tap('Today');
      expect(find.textContaining('8 sent · 4 heard back'), findsOneWidget);
      expect(find.text('Tomorrow Co'), findsOneWidget);
      expect(find.textContaining('2 things need you'), findsOneWidget);
      expect(find.textContaining('Jane'), findsNothing);
      await tester.drag(find.byType(ListView).first, const Offset(0, -380));
      await tester.pumpAndSettle();
      expect(find.textContaining('Review a waiting reply'), findsOneWidget);
      expect(
        find.textContaining('Mark as sent once you apply'),
        findsOneWidget,
      );
      await tap('Week');
      expect(find.text('All day'), findsOneWidget);
      await tap('Next interview');
      expect(find.text('Tomorrow Co'), findsOneWidget);
      await tap('Inbox');
      expect(find.text('Interview invitation'), findsOneWidget);
      expect(find.text('Outside this profile'), findsNothing);
      await tap('Find');
      expect(find.text('Not scored for this profile'), findsOneWidget);
      await tap('Skip for now');
      expect(writes, isEmpty);
      await tap('Undo skip');
      await tap('Search portals');
      await tester.enterText(
        find.widgetWithText(TextField, 'Keywords'),
        'Editor',
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Country code'),
        'DE',
      );
      await tester.pumpAndSettle();
      await tap('Start search');
      await tap('View positions');
      await tap('Search portals');
      await tap('Check last search');
      expect(find.textContaining('3 new positions'), findsOneWidget);
      expect(writes, ['search']);
      await tap('Load next page');
      await tap('View positions');
      await tap('Search portals');
      await tap('Check last search');
      expect(pageAttempts, 1);
      await tap('Retry same request');
      expect(find.textContaining('5 positions in this search'), findsOneWidget);
      expect(find.text('Load next page'), findsNothing);
      expect(writes, ['search', 'search', 'search']);
      writes.clear();
      await tap('View positions');
      await tap('Score position');
      await tap('Cancel');
      expect(writes, isEmpty);
      await tap('Score position');
      await tap('Score now');
      expect(scoreChecks, 0);
      await tap('Check score status');
      expect(scoreChecks, 1);
      expect(writes, ['score']);
      // Let the progress and score notices clear the bottom controls.
      for (var i = 0; i < 2; i++) {
        await tester.pump(const Duration(seconds: 5));
        await tester.pumpAndSettle();
      }
      writes.clear();
      await tap('Save');
      await tester.pump(const Duration(seconds: 5));
      await tester.pumpAndSettle();
      await tap('Saved');
      await tester.drag(find.byType(ListView).first, const Offset(0, -230));
      await tester.pumpAndSettle();
      await tap('Start application');
      await tap('Cancel');
      expect(writes, ['save']);
      await tap('Start application');
      await tap('Create draft');
      expect(writes, ['save', 'applications']);
      expect(find.text('Draft created from posting.'), findsOneWidget);
    },
  );

  testWidgets(
    'Proof Room reads only the selected live profile and drops late results',
    (tester) async {
      await tester.binding.setSurfaceSize(const Size(320, 640));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      FlutterSecureStorage.setMockInitialValues({
        'dossier.device.v1': jsonEncode({
          'origin': server,
          'token': 'device-token',
        }),
      });
      addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
      final lateList = Completer<http.Response>();
      final reads = <String>[];
      var enabled = true;
      final client = MockClient((request) async {
        final profile = request.url.queryParameters['profileId'];
        switch (request.url.path.split('/').last) {
          case 'session':
            return reply({
              'capabilities': {'documents.read': enabled, 'gmail.read': true},
            });
          case 'profiles':
            return reply({
              'items': [
                {'id': 'p1', 'name': 'Work'},
                {'id': 'p2', 'name': 'Personal'},
              ],
            });
          case 'applications':
            return reply({
              'items': [
                {
                  ...applicationRow(),
                  'profileId': profile,
                  'company': profile == 'p1' ? 'Acme' : 'Willow',
                },
              ],
              'nextCursor': null,
            });
          case 'documents':
            reads.add('${request.method}:$profile');
            if (profile == 'p1') return lateList.future;
            return reply({
              'items': [documentSummary()],
            });
          default:
            reads.add(request.url.path);
            return reply({}, 404);
        }
      });
      await tester.pumpWidget(liveApp((_) => LiveApi(server, client: client)));
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Open Proof Room'));
      await tester.pumpAndSettle();
      expect(reads, isEmpty);
      await tester.tap(find.text('Acme'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 350));
      await tester.tap(find.byTooltip('Close documents'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Work'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Personal').last);
      await tester.pumpAndSettle();
      expect(find.text('Acme'), findsNothing);
      await tester.tap(find.text('Willow'));
      await tester.pumpAndSettle();
      lateList.complete(
        reply({
          'items': [
            {...documentSummary(), 'kind': 'EMAIL'},
          ],
        }),
      );
      await tester.pumpAndSettle();
      expect(find.text('Resume'), findsOneWidget);
      expect(find.text('Email'), findsNothing);
      await tester.tap(find.byTooltip('Close documents'));
      await tester.pumpAndSettle();
      enabled = false;
      await tester.tap(find.byTooltip('Sync now'));
      await tester.pumpAndSettle();
      expect(find.text('Documents unavailable'), findsOneWidget);
      expect(reads, ['GET:p1', 'GET:p2']);
    },
  );

  testWidgets('LiveScreen dialog revokes capability and ignores late start', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(390, 844));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    FlutterSecureStorage.setMockInitialValues({
      'dossier.device.v1': jsonEncode({
        'origin': server,
        'token': 'device-token',
      }),
    });
    addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));

    final secondSession = Completer<http.Response>();
    final startReply = Completer<http.Response>();
    var sessionCalls = 0;
    var documentListCalls = 0;
    var detailCalls = 0;
    var starts = 0;
    var statuses = 0;
    final client = MockClient((request) async {
      switch (request.url.path) {
        case '/api/mobile/v1/session':
          sessionCalls += 1;
          if (sessionCalls > 1) return secondSession.future;
          return reply({
            'capabilities': {
              'documents.read': true,
              'documents.regenerateUnit': true,
            },
          });
        case '/api/mobile/v1/profiles':
          return reply({
            'items': [
              {'id': 'p1', 'name': 'Profile'},
            ],
          });
        case '/api/mobile/v1/applications':
          return reply({
            'items': [applicationRow()],
            'nextCursor': null,
          });
        case '/api/mobile/v1/applications/app-1/documents':
          documentListCalls += 1;
          return reply({
            'items': [documentSummary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          detailCalls += 1;
          return reply({
            ...documentSummary(),
            'units': [
              {'id': 'summary', 'label': 'Summary', 'text': 'Current summary'},
            ],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
          return reply({'items': []});
        case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations':
          starts += 1;
          return startReply.future;
        default:
          if (request.url.path.contains('/regenerations/')) statuses += 1;
          return reply({'error': 'not found'}, 404);
      }
    });
    final api = LiveApi(server, client: client);
    addTearDown(api.close);

    await tester.pumpWidget(liveApp((_) => api));
    await tester.pumpAndSettle();
    await tester.tap(find.text('List'));
    await tester.pumpAndSettle();
    expect(find.text('Acme'), findsOneWidget);

    await tester.tap(find.byTooltip('Sync now'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));
    expect(sessionCalls, 2);

    await tester.tap(find.text('Acme'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 200));
    await tester.tap(find.text('Resume'));
    await tester.pump(const Duration(milliseconds: 250));
    await tester.pump();
    expect(documentListCalls, 1);
    expect(detailCalls, 1);
    expect(find.text('Loading document…'), findsNothing);
    expect(find.textContaining('Could not load this document'), findsNothing);
    expect(find.text('Current summary'), findsOneWidget);
    expect(find.text('Regenerate'), findsOneWidget);

    await tester.ensureVisible(find.text('Regenerate'));
    await tester.pump(const Duration(milliseconds: 100));
    await tester.tap(find.text('Regenerate'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));
    expect(starts, 1);

    secondSession.complete(
      reply({
        'capabilities': {
          'documents.read': true,
          'documents.regenerateUnit': false,
        },
      }),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    if (find.text('Current summary').evaluate().isEmpty) {
      await tester.tap(find.text('Resume'));
      await tester.pump(const Duration(milliseconds: 250));
      await tester.pump();
    }
    expect(find.text('Current summary'), findsOneWidget);
    expect(find.text('Regenerate'), findsNothing);
    expect(find.text('Live view changed'), findsNothing);

    final documentsAfterRevoke = documentListCalls;
    final detailsAfterRevoke = detailCalls;
    startReply.complete(reply(regenerationRow('DONE')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 100));
    expect(find.text('Regeneration succeeded.'), findsNothing);
    expect(documentListCalls, documentsAfterRevoke);
    expect(detailCalls, detailsAfterRevoke);
    expect(starts, 1);
    expect(statuses, 0);

    await tester.tap(find.text('Close'));
    await tester.pump(const Duration(milliseconds: 250));
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump();
    expect(tester.takeException(), isNull);
  });
}
