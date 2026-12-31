import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/resume_sections.dart';

const origin = 'https://vitae.example';
final device = Device(Uri.parse(origin), 'test', deviceId: 'one');
Json row(String key, String name, {bool sidebar = false}) => {
  'key': key,
  'name': name,
  'sidebar': sidebar,
  'title': '',
  'hidden': false,
};
Json layout() => {
  'profileId': 'p',
  'revision': 'a' * 64,
  'entrySkills': true,
  'addresses': false,
  'split': true,
  'rows': [
    row('summary', 'Profile'),
    row('skills', 'Skills', sidebar: true),
    row('custom:c', 'Awards'),
  ],
};

void main() {
  testWidgets(
    'Saved layout requires consent and retries only the confirmed change',
    (t) async {
      final writes = <http.Request>[];
      final api = LiveApi(
        origin,
        client: MockClient((r) async {
          expect(r.url.path, '/api/mobile/v1/applications/saved/sent-sections');
          if (r.method == 'GET') {
            return http.Response(
              jsonEncode({
                ...layout(),
                'applicationId': 'saved',
                'followsBase': false,
                'addresses': writes.length == 2,
              }),
              200,
            );
          }
          writes.add(r);
          return http.Response('', writes.length == 1 ? 503 : 204);
        }),
      );
      addTearDown(api.close);
      await t.pumpWidget(
        MaterialApp(
          home: ResumeSectionsScreen(
            api: api,
            device: device,
            profile: 'p',
            application: 'saved',
            name: 'Example',
            writable: true,
            sent: true,
            allowSentLayout: true,
          ),
        ),
      );
      Future<void> tap(String label) async {
        final target = find.text(label).last;
        await t.ensureVisible(target);
        await t.tap(target);
        await t.pumpAndSettle();
      }

      await tap('Saved résumé layout');
      expect(find.text('Use base résumé layout'), findsNothing);
      await tap('Print link addresses');
      await tap('Cancel');
      expect(writes, isEmpty);
      await tap('Print link addresses');
      await tap('Update layout');
      expect(jsonDecode(writes.single.body), {
        'action': 'ADDRESS',
        'confirm': true,
        'revision': 'a' * 64,
      });
      await tap('Retry same change');
      expect(writes.length, 2);
      expect(writes.first.body, writes.last.body);
      expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        writes.first.headers['Idempotency-Key'],
        writes.last.headers['Idempotency-Key'],
      );
      expect(
        t
            .widget<SwitchListTile>(
              find.widgetWithText(SwitchListTile, 'Print link addresses'),
            )
            .value,
        isTrue,
      );
    },
  );
  for (final mode in ['skills', 'sent skills', 'draft sync', 'sent sync']) {
    final skills = mode.endsWith('skills');
    final sent = mode.startsWith('sent');
    testWidgets(
      '$mode supports cancellation and retries the exact confirmed change',
      (t) async {
        final writes = <http.Request>[];
        final action = skills ? DraftEntryAction.skills : DraftEntryAction.sync;
        final api = LiveApi(
          origin,
          client: MockClient((r) async {
            final base = {
              'applicationId': 'draft',
              'profileId': 'p',
              'revision': 'c' * 64,
            };
            if (r.url.path.endsWith('/draft-sections')) {
              return http.Response(
                jsonEncode({...layout(), ...base, 'followsBase': true}),
                200,
              );
            }
            expect(
              r.url.path,
              '/api/mobile/v1/applications/draft/${sent
                  ? skills
                        ? 'sent-entry-skills'
                        : 'sent-profile-sync'
                  : action.path}',
            );
            if (r.method == 'GET') {
              return http.Response(
                jsonEncode({
                  ...base,
                  'choices': [
                    if (skills)
                      {
                        'key': 'experience:one',
                        'name': 'Skills: Designer',
                        'format': 'SKILLS',
                        'fields': {
                          'options': [
                            {'key': 'a', 'name': 'Art'},
                            {'key': 'b', 'name': 'Type'},
                          ],
                          'selected': ['a', 'b'],
                        },
                      }
                    else ...[
                      {
                        'key': 'header',
                        'name': 'Contact details',
                        'format': 'TAKE',
                        'detail': 'Draft: Local\nProfile: Shared',
                      },
                      {
                        'key': 'project:one',
                        'name': 'Studio',
                        'format': 'TAKE',
                        'detail': 'Draft: Studio\nProfile: Workshop',
                      },
                      {
                        'key': 'update:education:one',
                        'name': 'Education',
                        'format': 'UPDATE',
                        'detail': 'School\nDraft: College\nProfile: University',
                      },
                    ],
                  ],
                }),
                200,
              );
            }
            writes.add(r);
            return http.Response('', writes.length == 1 ? 503 : 204);
          }),
        );
        addTearDown(api.close);
        await t.pumpWidget(
          MaterialApp(
            home: ResumeSectionsScreen(
              api: api,
              device: device,
              profile: 'p',
              application: 'draft',
              name: 'Example',
              writable: true,
              sent: sent,
              entries: (
                add: false,
                push: false,
                pull: false,
                header: false,
                edit: false,
                skills: skills,
                sync: !skills,
                combined: false,
              ),
            ),
          ),
        );
        await t.pumpAndSettle();
        Future<void> tap(String name) async {
          final target = find.text(name).last;
          await t.ensureVisible(target);
          await t.tap(target);
          await t.pumpAndSettle();
        }

        for (final cancel in [true, false]) {
          await tap(action.label);
          if (sent && !skills) {
            expect(
              find.textContaining(
                'omissions, references and delivery settings',
              ),
              findsOneWidget,
            );
            expect(find.text('Choose entry skills'), findsNothing);
          }
          if (skills) {
            await tap('Skills: Designer');
            if (sent) {
              expect(
                find.textContaining('overall skill visibility setting'),
                findsOneWidget,
              );
            }
            await tap('Hide all skills');
            await tap('Use entry order');
            await t.tap(find.byTooltip('Move Type up'));
            await t.pumpAndSettle();
          } else {
            expect(find.textContaining('University'), findsOneWidget);
            expect(
              t
                  .widgetList<CheckboxListTile>(find.byType(CheckboxListTile))
                  .every((c) => c.value == false),
              isTrue,
            );
            await tap('Contact details');
          }
          expect(writes, isEmpty);
          await tap(
            cancel
                ? 'Cancel'
                : skills
                ? 'Save skills'
                : 'Apply sync',
          );
        }
        expect(jsonDecode(writes.single.body), {
          'confirm': true,
          'revision': 'c' * 64,
          if (skills) ...{
            'unitId': 'experience:one',
            'skills': ['b', 'a'],
          } else
            'take': ['header'],
        });
        await tap('Retry same change');
        expect(writes.length, 2);
        expect(writes.first.body, writes.last.body);
        expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
        expect(
          writes.first.headers['Idempotency-Key'],
          writes.last.headers['Idempotency-Key'],
        );
      },
    );
  }
  for (final (combined, sent, missingLayout) in [
    (false, false, false),
    (true, false, false),
    (false, true, false),
    (true, true, false),
    (true, true, true),
  ]) {
    testWidgets(
      '${combined ? 'Combined edit' : 'Entry details'}${sent ? ' on sent copy' : ''}${missingLayout ? ' without layout' : ''} preserves dates and excludes text on retry',
      (t) async {
        final writes = <http.Request>[];
        final id = combined ? 'project:one' : 'certification:one';
        final fields = combined
            ? {
                'name': 'Studio',
                'link': '',
                'startYear': 2021,
                'startMonth': null,
                'endYear': null,
                'endMonth': null,
                'current': false,
              }
            : {
                'issuer': 'Guild',
                'credentialId': '42',
                'year': 2021,
                'month': null,
                'expiryYear': null,
                'expiryMonth': null,
                'link': '',
              };
        final api = LiveApi(
          origin,
          client: MockClient((r) async {
            final base = {
              'applicationId': 'draft',
              'profileId': 'p',
              'revision': 'c' * 64,
            };
            if (!sent && r.url.path.endsWith('/draft-sections')) {
              return http.Response(
                jsonEncode({...layout(), ...base, 'followsBase': true}),
                200,
              );
            }
            if (combined &&
                r.url.path.endsWith(
                  sent ? '/sent-entry-skills' : '/draft-entry-skills',
                )) {
              expect(r.method, 'GET');
              if (missingLayout) return http.Response('', 409);
              return http.Response(
                jsonEncode({
                  ...base,
                  'revision': 'd' * 64,
                  'choices': [
                    {
                      'key': id,
                      'name': 'Studio',
                      'format': 'SKILLS',
                      'fields': {
                        'options': [
                          {'key': 'art', 'name': 'Design'},
                        ],
                        'selected': ['art'],
                      },
                    },
                  ],
                }),
                200,
              );
            }
            expect(
              r.url.path,
              '/api/mobile/v1/applications/draft/${sent ? 'sent-entry-details' : 'draft-entry-details'}',
            );
            if (r.method == 'GET') {
              return http.Response(
                jsonEncode({
                  ...base,
                  'choices': [
                    {
                      'key': id,
                      'name': combined ? 'Studio' : 'Award',
                      'format': combined ? 'projects' : 'certifications',
                      'fields': fields,
                    },
                  ],
                }),
                200,
              );
            }
            writes.add(r);
            return http.Response('', writes.length == 1 ? 503 : 204);
          }),
        );
        addTearDown(api.close);
        await t.pumpWidget(
          MaterialApp(
            home: ResumeSectionsScreen(
              api: api,
              device: device,
              profile: 'p',
              application: 'draft',
              name: 'Example',
              writable: true,
              sent: sent,
              entries: (
                add: false,
                push: false,
                pull: false,
                header: false,
                edit: true,
                skills: combined,
                sync: false,
                combined: combined,
              ),
            ),
          ),
        );
        await t.pumpAndSettle();
        Future<void> tap(String name) async {
          final target = find.text(name).last;
          await t.ensureVisible(target);
          await t.tap(target);
          await t.pumpAndSettle();
        }

        expect(find.text('Add a résumé entry'), findsNothing);
        await tap('Edit entry details');
        await tap(combined ? 'Studio' : 'Award');
        expect(find.text('2021'), findsOneWidget);
        if (combined) {
          await t.enterText(
            find.byKey(const ValueKey('draft-name')),
            'College',
          );
          if (missingLayout) {
            expect(find.text('Edit linked skills'), findsNothing);
          } else {
            await tap('Edit linked skills');
            if (sent) {
              expect(
                find.textContaining('overall skill visibility setting'),
                findsOneWidget,
              );
            }
            await tap('Hide all skills');
            await tap('Use selection');
            expect(
              find.text('Skill line hidden on this entry'),
              findsOneWidget,
            );
          }
        } else {
          expect(find.byKey(const ValueKey('draft-name')), findsNothing);
          await t.enterText(
            find.byKey(const ValueKey('draft-issuer')),
            'College',
          );
        }
        await t.pumpAndSettle();
        await tap('Review details');
        await tap('Keep editing');
        expect(writes, isEmpty);
        await tap('Review details');
        await tap('Save details');
        expect(jsonDecode(writes.single.body), {
          'revision': 'c' * 64,
          'confirm': true,
          'unitId': id,
          'entry': {...fields, (combined ? 'name' : 'issuer'): 'College'},
          if (combined && !missingLayout) ...{
            'skills': [],
            'skillsRevision': 'd' * 64,
          },
        });
        await tap('Retry same change');
        if (sent) {
          expect(
            find.text('Sent copy updated. Nothing was resent.'),
            findsOneWidget,
          );
        }
        expect(writes.length, 2);
        expect(writes.first.body, writes.last.body);
        expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
        expect(
          writes.first.headers['Idempotency-Key'],
          writes.last.headers['Idempotency-Key'],
        );
      },
    );
  }
  for (final mode in ['refresh', 'edit', 'sent']) {
    final refresh = mode == 'refresh';
    final sent = mode == 'sent';
    testWidgets('résumé header $mode previews, cancels and retries', (t) async {
      final writes = <http.Request>[];
      final header = {
        'name': 'Example',
        'headline': 'Draft',
        'phone': '',
        'email': '',
        'city': '',
        'country': '',
        'links': [],
      };
      final api = LiveApi(
        origin,
        client: MockClient((r) async {
          final base = {
            'applicationId': 'draft',
            'profileId': 'p',
            'revision': 'c' * 64,
          };
          if (r.url.path.endsWith('/draft-sections')) {
            return http.Response(
              jsonEncode({...layout(), ...base, 'followsBase': true}),
              200,
            );
          }
          expect(
            r.url.path,
            '/api/mobile/v1/applications/draft/${sent ? 'sent' : 'draft'}-header',
          );
          if (r.method == 'GET') {
            return http.Response(
              jsonEncode({
                ...base,
                'choices': [],
                'header': header,
                if (!sent) 'profileHeader': {...header, 'headline': 'Shared'},
              }),
              200,
            );
          }
          writes.add(r);
          return http.Response('', writes.length == 1 ? 503 : 204);
        }),
      );
      addTearDown(api.close);
      await t.pumpWidget(
        MaterialApp(
          home: ResumeSectionsScreen(
            api: api,
            device: device,
            profile: 'p',
            application: 'draft',
            name: 'Example',
            writable: true,
            entries: (
              add: false,
              push: false,
              pull: false,
              header: !sent,
              edit: false,
              skills: false,
              sync: false,
              combined: false,
            ),
            sent: sent,
          ),
        ),
      );
      await t.pumpAndSettle();
      Future<void> tap(String name) async {
        final target = find.text(name).last;
        await t.ensureVisible(target);
        await t.tap(target);
        await t.pumpAndSettle();
      }

      await tap('Edit résumé header');
      if (sent) expect(find.text('Use profile header'), findsNothing);
      await t.enterText(
        find.byKey(const ValueKey('header-headline')),
        'Private',
      );
      await t.pumpAndSettle();
      for (final confirm in [false, true]) {
        await tap(refresh ? 'Use profile header' : 'Review');
        if (refresh) expect(find.text('Headline: Shared'), findsOneWidget);
        expect(writes, isEmpty);
        await tap(
          confirm
              ? (refresh ? 'Replace header' : 'Save header')
              : 'Keep editing',
        );
      }
      expect(jsonDecode(writes.single.body), {
        'revision': 'c' * 64,
        'confirm': true,
        if (refresh)
          'useProfile': true
        else
          'header': {...header, 'headline': 'Private'},
      });
      await tap('Retry same change');
      if (sent) {
        expect(
          find.text('Sent copy updated. Nothing was resent.'),
          findsOneWidget,
        );
      }
      expect(writes.length, 2);
      expect(writes.first.body, writes.last.body);
      expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        writes.first.headers['Idempotency-Key'],
        writes.last.headers['Idempotency-Key'],
      );
    });
  }
  for (final id in [
    'project:one',
    'custom-inline:languages',
    'project:refresh',
    'project:sent-share',
    'project:sent-refresh',
  ]) {
    final sent = id.startsWith('project:sent-');
    final push = !id.endsWith('refresh');
    final copyLabel = id.startsWith('custom-inline:')
        ? 'Copy all lines'
        : 'Copy entry';
    testWidgets(
      'profile transfer $id requires confirmation and identical retry',
      (t) async {
        final writes = <http.Request>[];
        final api = LiveApi(
          origin,
          client: MockClient((r) async {
            final base = {
              'applicationId': 'draft',
              'profileId': 'p',
              'revision': 'c' * 64,
            };
            if (r.url.path.endsWith('/draft-sections')) {
              return http.Response(
                jsonEncode({...layout(), ...base, 'followsBase': true}),
                200,
              );
            }
            expect(
              r.url.path,
              '/api/mobile/v1/applications/draft/${sent ? 'sent' : 'draft'}-profile-${push ? 'push' : 'pull'}',
            );
            if (r.method == 'GET') {
              return http.Response(
                jsonEncode({
                  ...base,
                  'choices': [
                    {
                      'key': id,
                      'name': 'Studio',
                      'detail': 'Saved wording',
                      'format': push ? 'SHARE' : 'UPDATE',
                    },
                  ],
                }),
                200,
              );
            }
            writes.add(r);
            return http.Response('', writes.length == 1 ? 503 : 204);
          }),
        );
        addTearDown(api.close);
        await t.pumpWidget(
          MaterialApp(
            home: ResumeSectionsScreen(
              api: api,
              device: device,
              profile: 'p',
              application: 'draft',
              name: 'Example',
              writable: true,
              sent: sent,
              entries: (
                add: false,
                push: push,
                pull: !push,
                header: false,
                edit: false,
                skills: false,
                sync: false,
                combined: false,
              ),
            ),
          ),
        );
        await t.pumpAndSettle();
        Future<void> tap(String name) async {
          final target = find.text(name).last;
          await t.ensureVisible(target);
          await t.tap(target);
          await t.pumpAndSettle();
        }

        expect(find.text('Add a résumé entry'), findsNothing);
        for (final confirm in [false, true]) {
          await tap(push ? 'Copy to shared profile' : 'Update from profile');
          await tap(push ? 'Studio' : 'Update · Studio');
          expect(find.text('Saved wording'), findsOneWidget);
          expect(writes, isEmpty);
          await tap(confirm ? (push ? copyLabel : 'Update details') : 'Cancel');
        }
        expect(jsonDecode(writes.single.body), {
          'revision': 'c' * 64,
          'confirm': true,
          'unitId': id,
          if (push) 'share': true,
        });
        await tap('Retry same change');
        expect(writes.length, 2);
        expect(writes.last.body, writes.first.body);
        if (sent && push) {
          expect(
            find.text('Copied to the shared profile. Nothing was resent.'),
            findsOneWidget,
          );
        }
        expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
        expect(
          writes.first.headers['Idempotency-Key'],
          writes.last.headers['Idempotency-Key'],
        );
      },
    );
  }
  for (final (sent, append) in [
    (false, false),
    (false, true),
    (true, false),
    (true, true),
  ]) {
    final createLabel = sent
        ? 'New section for this copy'
        : 'New section for this draft';
    testWidgets(
      '${sent ? 'sent' : 'draft'} inline ${append ? 'item' : 'section'} requires consent and identical retry',
      (t) async {
        final writes = <http.Request>[];
        final api = LiveApi(
          origin,
          client: MockClient((r) async {
            final base = {
              'applicationId': 'draft',
              'profileId': 'p',
              'revision': 'c' * 64,
            };
            if (r.url.path.endsWith('/draft-sections')) {
              return http.Response(
                jsonEncode({...layout(), ...base, 'followsBase': true}),
                200,
              );
            }
            expect(
              r.url.path,
              '/api/mobile/v1/applications/draft/${sent ? 'sent' : 'draft'}-custom-${append ? 'items' : 'sections'}',
            );
            if (r.method == 'GET') {
              return http.Response(
                jsonEncode({
                  ...base,
                  'choices': [
                    if (append)
                      {
                        'key': 'custom:s',
                        'name': 'Interests',
                        'format': 'INLINE',
                      },
                  ],
                }),
                200,
              );
            }
            writes.add(r);
            return http.Response('', writes.length == 1 ? 503 : 204);
          }),
        );
        addTearDown(api.close);
        await t.pumpWidget(
          MaterialApp(
            home: ResumeSectionsScreen(
              api: api,
              device: device,
              profile: 'p',
              application: 'draft',
              name: 'Example',
              writable: true,
              createSection: !append,
              addItem: append,
              sent: sent,
            ),
          ),
        );
        await t.pumpAndSettle();
        Future<void> tap(String label) async {
          final target = find.text(label).last;
          await t.ensureVisible(target);
          await t.tap(target);
          await t.pumpAndSettle();
        }

        expect(find.text('Add from profile'), findsNothing);
        if (append) {
          expect(find.text(createLabel), findsNothing);
          await tap('Add item to custom section');
          await tap('Interests (Inline)');
        } else {
          await tap(createLabel);
          await t.enterText(
            find.byKey(const ValueKey('custom-title')),
            'Interests',
          );
          await tap('Entries');
          await tap('Inline');
          await tap('Next: first item');
        }
        expect(find.text('Show on resumes'), findsNothing);
        final text = append ? 'a' * 10000 : 'Climbing';
        await t.enterText(find.byKey(const ValueKey('custom-title')), text);
        await t.pump();
        await tap(append ? 'Review item' : 'Review section');
        expect(
          find.textContaining(
            sent ? 'Hidden sections stay hidden.' : 'own profile copy',
          ),
          findsOneWidget,
        );
        await tap('Keep editing');
        expect(writes, isEmpty);
        await tap(append ? 'Review item' : 'Review section');
        await tap(append ? 'Add item' : 'Create section');
        expect(jsonDecode(writes.single.body), {
          if (append) 'section': 'custom:s' else 'title': 'Interests',
          'format': 'INLINE',
          'item': {'title': text},
          'revision': 'c' * 64,
          'confirm': true,
        });
        await tap('Retry same change');
        expect(writes.length, 2);
        expect(writes.first.body, writes.last.body);
        expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
        expect(
          writes.first.headers['Idempotency-Key'],
          writes.last.headers['Idempotency-Key'],
        );
      },
    );
  }
  testWidgets(
    'adding references requires consent and retries the original request',
    (tester) async {
      final writes = <http.Request>[];
      final api = LiveApi(
        origin,
        client: MockClient((r) async {
          if (r.url.path.endsWith('/draft-sections')) {
            return http.Response(
              jsonEncode({
                ...layout(),
                'applicationId': 'draft',
                'followsBase': true,
              }),
              200,
            );
          }
          expect(
            r.url.path,
            '/api/mobile/v1/applications/draft/draft-section-additions',
          );
          expect(r.url.queryParameters, {'profileId': 'p'});
          if (r.method == 'GET') {
            return http.Response(
              jsonEncode({
                'applicationId': 'draft',
                'profileId': 'p',
                'revision': 'b' * 64,
                'choices': [
                  {'key': 'references', 'name': 'References'},
                ],
              }),
              200,
            );
          }
          writes.add(r);
          return http.Response('', writes.length == 1 ? 503 : 204);
        }),
      );
      addTearDown(api.close);
      await tester.pumpWidget(
        MaterialApp(
          home: ResumeSectionsScreen(
            api: api,
            device: device,
            profile: 'p',
            application: 'draft',
            name: 'Example',
            writable: true,
            addSection: true,
          ),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(String label) async {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      await tap('Add from profile');
      await tap('References');
      expect(find.textContaining('contact details'), findsOneWidget);
      await tap('Cancel');
      expect(writes, isEmpty);
      await tap('Add from profile');
      await tap('References');
      await tap('Add to draft');
      expect(jsonDecode(writes.single.body), {
        'revision': 'b' * 64,
        'section': 'references',
        'confirm': true,
      });
      await tap('Retry same change');
      expect(writes.length, 2);
      expect(writes.last.body, writes.first.body);
      expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        writes.last.headers['Idempotency-Key'],
        writes.first.headers['Idempotency-Key'],
      );
    },
  );
  test(
    'draft section projection must match both application and profile',
    () async {
      final data = layout()
        ..addAll({'applicationId': 'draft', 'followsBase': true});
      final api = LiveApi(
        origin,
        client: MockClient((_) async => http.Response(jsonEncode(data), 200)),
      );
      await expectLater(
        api.resumeSections(device, 'p', application: 'other'),
        throwsFormatException,
      );
      await expectLater(
        api.resumeSections(device, 'other', application: 'draft'),
        throwsFormatException,
      );
      await expectLater(api.resumeSections(device, 'p'), throwsFormatException);
      data.remove('followsBase');
      await expectLater(
        api.resumeSections(device, 'p', application: 'draft'),
        throwsFormatException,
      );
    },
  );
  for (final scenario in ['retry', 'lost scope', 'read only']) {
    testWidgets('draft layout reset: $scenario', (tester) async {
      var active = true;
      final state = layout()
        ..addAll({'applicationId': 'draft', 'followsBase': false});
      final writes = <http.Request>[];
      final api = LiveApi(
        origin,
        client: MockClient((r) async {
          expect(
            r.url.path,
            '/api/mobile/v1/applications/draft/draft-sections',
          );
          expect(r.url.queryParameters, {'profileId': 'p'});
          if (r.method == 'GET') return http.Response(jsonEncode(state), 200);
          writes.add(r);
          if (writes.length == 1) return http.Response('', 503);
          state['followsBase'] = true;
          return http.Response('', 204);
        }),
      );
      await tester.pumpWidget(
        MaterialApp(
          home: ResumeSectionsScreen(
            api: api,
            device: device,
            profile: 'p',
            name: 'Example',
            application: 'draft',
            writable: scenario != 'read only',
            current: () => active,
          ),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(String label) async {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      const button = 'Use base résumé layout';
      if (scenario == 'read only') {
        expect(find.text('This connection is read-only.'), findsOneWidget);
        expect(find.text(button), findsNothing);
        return;
      }
      await tap(button);
      await tap('Cancel');
      expect(writes, isEmpty);
      await tap(button);
      if (scenario == 'lost scope') active = false;
      await tap('Follow base');
      if (!active) {
        expect(writes, isEmpty);
        return;
      }
      expect(jsonDecode(writes.single.body), {
        'action': 'FOLLOW',
        'revision': 'a' * 64,
      });
      await tap('Retry same change');
      expect(writes, hasLength(2));
      expect(writes.first.body, writes.last.body);
      expect(writes.first.headers['idempotency-key'], hasLength(64));
      expect(
        writes.first.headers['idempotency-key'],
        writes.last.headers['idempotency-key'],
      );
      expect(find.text(button), findsNothing);
    });
  }
  test(
    'section projection rejects mismatched profiles and duplicate rows',
    () async {
      final data = layout();
      final api = LiveApi(
        origin,
        client: MockClient(
          (r) async => http.Response.bytes(utf8.encode(jsonEncode(data)), 200),
        ),
      );
      await expectLater(
        api.resumeSections(device, 'other'),
        throwsFormatException,
      );
      data['rows'][0]['title'] = '😀' * 100;
      expect(
        (await api.resumeSections(device, 'p')).rows.first.title,
        '😀' * 100,
      );
      data['rows'].add(data['rows'][0]);
      await expectLater(api.resumeSections(device, 'p'), throwsFormatException);
    },
  );
  for (final scenario in ['read-only', 'unconfirmed', 'conflict']) {
    testWidgets('layout: $scenario', (tester) async {
      final state = layout();
      final writes = <http.Request>[];
      final api = LiveApi(
        origin,
        client: MockClient((r) async {
          expect(r.url.path, '/api/mobile/v1/profile/resume-sections');
          expect(r.url.queryParameters, {'profileId': 'p'});
          if (r.method == 'GET') return http.Response(jsonEncode(state), 200);
          writes.add(r);
          final body = jsonDecode(r.body);
          if (writes.length == 1) {
            if (scenario == 'unconfirmed') return http.Response('', 503);
            state['revision'] = 'b' * 64;
            return http.Response('', 409);
          }
          expect(body['revision'], state['revision']);
          if (scenario == 'unconfirmed') {
            expect(body['action'], 'HIDE');
            expect(body['section'], 'custom:c');
            state['rows'][2]['hidden'] = true;
          } else {
            expect(body['section'], 'summary');
            expect(body['action'], 'TITLE');
            state['rows'][0]['title'] = body['title'];
          }
          state['revision'] = 'c' * 64;
          return http.Response('', 204);
        }),
      );
      await tester.pumpWidget(
        MaterialApp(
          home: ResumeSectionsScreen(
            api: api,
            device: device,
            profile: 'p',
            name: 'Studio',
            writable: scenario != 'read-only',
          ),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(Finder f) async {
        await tester.ensureVisible(f);
        await tester.pumpAndSettle();
        await tester.tap(f);
        await tester.pumpAndSettle();
      }

      expect(find.text('Main column'), findsOneWidget);
      expect(find.text('Sidebar'), findsOneWidget);
      expect(find.byTooltip('Rename Awards'), findsNothing);
      if (scenario == 'read-only') {
        expect(find.byTooltip('Hide Profile'), findsNothing);
        expect(writes, isEmpty);
        return;
      }
      expect(
        tester
            .widget<IconButton>(
              find.byWidgetPredicate(
                (w) => w is IconButton && w.tooltip == 'Move Skills up',
              ),
            )
            .onPressed,
        isNull,
      );
      if (scenario == 'unconfirmed') {
        await tap(find.byTooltip('Hide Awards'));
        expect(writes, hasLength(1));
        await tap(find.text('Retry same change'));
        expect(writes.last.body, writes.first.body);
        expect(
          writes.last.headers['idempotency-key'],
          writes.first.headers['idempotency-key'],
        );
        expect(find.byTooltip('Show Awards'), findsOneWidget);
      } else {
        await tap(find.byTooltip('Rename Profile'));
        await tester.enterText(find.byType(TextFormField), 'Introduction');
        await tap(find.text('Save heading'));
        await tap(find.text('Reload sections'));
        expect(writes, hasLength(1));
        expect(find.text('Unsaved: Introduction'), findsOneWidget);
        await tap(find.byTooltip('Rename Profile'));
        await tap(find.text('Save heading'));
        expect(find.text('Introduction'), findsOneWidget);
        expect(
          writes.last.headers['idempotency-key'],
          isNot(writes.first.headers['idempotency-key']),
        );
      }
      expect(writes, hasLength(2));
      expect(writes.first.headers['idempotency-key'], hasLength(64));
    });
  }
}
