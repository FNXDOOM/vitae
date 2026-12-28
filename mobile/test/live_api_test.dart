import 'dart:convert';

import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/data/position.dart';
import 'package:vitae_mobile/design/tokens.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

const server = 'https://dossier.example';
final device = Device(Uri.parse(server), 'device-token');
http.Response json(Object body) =>
    http.Response.bytes(utf8.encode(jsonEncode(body)), 200);
Json row(String id) => {
  'id': id,
  'profileId': 'p1',
  'company': 'Müller',
  'role': 'Design',
  'status': 'SENT',
  'revision': '2026-12-19T12:34:56.123Z',
  'sentAt': '2026-12-19T12:34:56Z',
  'location': '',
  'mode': '',
  'postingUrl': '',
  'salary': '',
};
Json documentRow(String id, [String kind = 'RESUME']) => {
  'id': id,
  'kind': kind,
  'themeId': 'theme-1',
  'writtenWith': 'model-1',
  'updatedAt': '2026-12-19T12:34:56.123Z',
  'revision': '2026-12-19T12:34:56.123Z',
  'versionCount': 3,
  'trimmedCount': 2,
};
Json unitRow(String id) => {
  'id': id,
  'label': 'Experience',
  'text': 'Led a project',
};
Json versionRow(String id, [String cause = 'WRITTEN']) => {
  'id': id,
  'cause': cause,
  'detail': 'Initial write',
  'writtenWith': 'model-1',
  'createdAt': '2026-12-18T09:30:00Z',
};
Json regenerationRow([String status = 'QUEUED']) => {
  'jobId': 'job-1',
  'status': status,
  'step': status == 'RUNNING' ? 'Rewriting' : null,
  'error': status == 'FAILED' ? 'The regeneration failed.' : null,
  'jobRevision': '2026-12-19T12:35:56.123456789Z',
  'retryable': false,
  'outcomeUnknown': false,
  'documentRevision': '2026-12-19T12:34:56.123Z',
  'currentLatestVersion': {
    'id': 'ver-1',
    'createdAt': '2026-12-19T12:34:56.123Z',
  },
  'outcome': status == 'DONE' ? 'rewritten' : null,
};

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  test(
    'base résumé uses only the selected profile and safe attachment names',
    () async {
      var filename = 'Ana%20%E2%80%93%20Resume.pdf';
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          expect(request.url.path, '/api/mobile/v1/profile/resume.pdf');
          expect(request.url.queryParameters, {'profileId': 'p1'});
          expect(request.headers['authorization'], 'Bearer device-token');
          expect(request.followRedirects, isFalse);
          return http.Response.bytes(
            ascii.encode('%PDF-1.7\n%%EOF\n'),
            200,
            headers: {
              'content-type': 'application/pdf',
              'content-disposition': "attachment; filename*=UTF-8''$filename",
            },
          );
        }),
      );
      addTearDown(api.close);
      final result = await api.baseResumePdf(device, 'p1');
      expect(result.filename, 'Ana – Resume.pdf');
      expect(ascii.decode(result.bytes), '%PDF-1.7\n%%EOF\n');
      for (final bad in [
        '..%2Fx.pdf',
        '%xx.pdf',
        'x.exe',
        'NUL.pdf',
        'COM1%20.pdf',
        '%20hidden.pdf',
        'LPT%C2%B2.pdf',
      ]) {
        filename = bad;
        expect((await api.baseResumePdf(device, 'p1')).filename, 'Resume.pdf');
      }
      expect(
        () => api.baseResumePdf(device, '../other'),
        throwsFormatException,
      );
    },
  );
  test('PDF is revision scoped and rejects incomplete downloads', () async {
    final document = DocumentDetail.fromJson({
      ...documentRow('doc-1'),
      'units': [unitRow('summary')],
      'trimmed': null,
    });
    var complete = true;
    final api = LiveApi(
      server,
      client: MockClient((request) async {
        expect(
          request.url.path,
          '/api/mobile/v1/applications/app/documents/RESUME/pdf',
        );
        expect(request.url.queryParameters, {
          'profileId': 'p1',
          'revision': document.revision,
        });
        expect(request.headers['authorization'], 'Bearer device-token');
        expect(request.followRedirects, isFalse);
        return http.Response.bytes(
          ascii.encode(complete ? '%PDF-1.7\n%%EOF\n' : '%PDF-1.7\ntruncated'),
          200,
          headers: {'content-type': 'application/pdf'},
        );
      }),
    );
    addTearDown(api.close);
    expect(await api.exportPdf(device, 'p1', 'app', document), isNotEmpty);
    complete = false;
    await expectLater(
      api.exportPdf(device, 'p1', 'app', document),
      throwsFormatException,
    );
  });

  test(
    'refinement pins the saved version and rejects an unrelated status',
    () async {
      final document = DocumentDetail.fromJson({
        ...documentRow('doc-1'),
        'units': [unitRow('summary')],
        'trimmed': null,
      });
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          if (request.method == 'POST') {
            expect(jsonDecode(request.body), {
              'operation': 'refine',
              'original': {'id': 'doc-1', 'revision': document.revision},
              'expectedApplicationRevision': document.revision,
              'request': 'Shorten this.',
            });
            return json({'jobId': 'job-1', 'status': 'RUNNING'});
          }
          return json({'jobId': 'job-2', 'status': 'DONE'});
        }),
      );
      addTearDown(api.close);
      final result = await api.startDocumentAI(
        device,
        'p1',
        'app',
        document.kind,
        document.revision,
        'test-refinement-001',
        original: document,
        instruction: 'Shorten this.',
      );
      expect(result.isConfirmedSuccess, isFalse);
      await expectLater(
        api.documentAIStatus(device, 'p1', 'app', document.kind, result.jobId),
        throwsFormatException,
      );
    },
  );
  test(
    'HTTPS origin and credential binding are checked before network access',
    () async {
      for (final value in [
        'http://dossier.example',
        'https://user@dossier.example',
        'https://dossier.example/a',
        'https://dossier.example?test',
      ]) {
        expect(() => serverOrigin(value), throwsA(isA<LiveError>()));
      }
      final api = LiveApi(
        'https://other.example',
        client: MockClient((_) async => fail('sent to wrong origin')),
      );
      await expectLater(api.session(device), throwsA(isA<LiveError>()));
    },
  );

  test(
    'unsave uses the position revision and requires a 204 response',
    () async {
      final job = Position.fromJson({
        'id': 'job-1',
        'revision': '2026-12-19T12:34:56.123Z',
        'title': 'Designer',
        'company': 'Müller',
        'location': '',
        'source': 'Board',
        'salary': '',
        'description': '',
        'complete': false,
        'url': '',
        'remote': null,
        'score': null,
        'postedAt': null,
      });
      var status = 204;
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          expect(request.method, 'POST');
          expect(request.url.path, '/api/mobile/v1/positions/job-1/unsave');
          expect(request.url.queryParameters, {'profileId': 'p1'});
          expect(request.headers['authorization'], 'Bearer device-token');
          expect(jsonDecode(request.body), {'revision': job.revision});
          return http.Response('', status);
        }),
      );
      addTearDown(api.close);

      await api.unsavePosition(device, 'p1', job);
      status = 409;
      await expectLater(
        api.unsavePosition(device, 'p1', job),
        throwsA(
          isA<LiveError>().having((error) => error.status, 'status', 409),
        ),
      );
    },
  );

  test(
    'browser gets only the pairing id; exchange follows approval, then restore and revoke',
    () async {
      FlutterSecureStorage.setMockInitialValues({});
      var polls = 0;
      final api = LiveApi(
        server,
        client: MockClient((req) async {
          expect(req.followRedirects, false);
          switch (req.url.pathSegments.last) {
            case 'pairings':
              return json({
                'id': 'pair_abc',
                'code': '012345',
                'secret': 'private',
                'expiresAt': '2026-12-19T12:00:00Z',
                'pollAfterMs': 2000,
              });
            case 'pair_abc':
              expect(req.headers['X-Dossier-Pairing-Secret'], 'private');
              return json({'status': ++polls == 1 ? 'PENDING' : 'APPROVED'});
            case 'exchange':
              expect(polls, 2);
              expect(jsonDecode(req.body), {'secret': 'private'});
              return json({'token': 'device-token'});
            case 'session':
              expect(req.method, 'DELETE');
              expect(req.headers['authorization'], 'Bearer device-token');
              return http.Response('', 204);
            default:
              fail('unexpected route');
          }
        }),
      );
      final pairing = await api.start();
      expect(
        pairing.approval(api.origin).toString(),
        '$server/pair?id=pair_abc',
      );
      expect(pairing.code, '012345');
      expect(await api.poll(pairing), isNull);
      final issued = await api.poll(pairing);
      await issued!.save();
      await api.revoke((await Device.load())!);
      await Device.forget();
      expect(await Device.load(), isNull);
    },
  );

  test(
    'legacy device restoration migrates a stable non-secret identifier',
    () async {
      FlutterSecureStorage.setMockInitialValues({
        'dossier.device.v1': jsonEncode({
          'origin': server,
          'token': 'device-token',
        }),
      });
      addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));

      final first = (await Device.load())!;
      final raw = await FlutterSecureStorage().read(key: 'dossier.device.v1');
      final saved = jsonDecode(raw!) as Json;
      expect(saved['deviceId'], first.deviceId);
      expect(first.deviceId, hasLength(32));

      final restored = (await Device.load())!;
      expect(restored.deviceId, first.deviceId);
      expect(restored.origin, first.origin);
    },
  );

  test(
    'sync follows cursors, scopes rows and submits the original revision on conflict',
    () async {
      final api = LiveApi(
        server,
        client: MockClient((req) async {
          if (req.method == 'PATCH') {
            expect(jsonDecode(req.body), {
              'profileId': 'p1',
              'expectedUpdatedAt': row('a')['revision'],
              'status': 'INTERVIEW',
            });
            return http.Response('', 409);
          }
          if (req.method == 'POST') {
            expect(req.headers['Idempotency-Key'], 'stable-key-for-retry');
            expect(jsonDecode(req.body)['status'], 'DRAFT');
            return json({...row('new'), 'status': 'DRAFT', 'sentAt': null});
          }
          final query = req.url.queryParameters;
          if (query['profileId'] == 'p2') {
            return json({
              'items': [row('wrong')],
            });
          }
          expect(query['profileId'], 'p1');
          if (query['cursor'] == null) {
            return json({
              'items': [row('a')],
              'nextCursor': 'next+page',
            });
          }
          expect(query['cursor'], 'next+page');
          return json({
            'items': [row('b')],
            'nextCursor': null,
          });
        }),
      );
      final items = await api.applications(device, 'p1');
      expect(items.map((item) => item.id), ['a', 'b']);
      expect(items.first.company, 'Müller');
      await expectLater(
        api.applications(device, 'p2'),
        throwsA(isA<LiveError>()),
      );
      await expectLater(
        api.move(device, 'p1', items.first, DossierStage.interview),
        throwsA(isA<LiveError>().having((e) => e.status, 'status', 409)),
      );
      expect(items.first.stage, DossierStage.sent);
      expect(
        (await api.create(
          device,
          'p1',
          'Müller',
          'Design',
          'stable-key-for-retry',
        )).stage,
        DossierStage.draft,
      );
    },
  );

  test(
    'first send submits the current revision and reads the sent row',
    () async {
      final api = LiveApi(
        server,
        client: MockClient((req) async {
          if (req.method == 'PATCH') {
            expect(jsonDecode(req.body), {
              'profileId': 'p1',
              'expectedUpdatedAt': row('a')['revision'],
              'status': 'SENT',
              'sentVia': 'PORTAL',
            });
            return json(row('a'));
          }
          return json({
            'items': [
              {...row('a'), 'status': 'DRAFT', 'sentAt': null},
            ],
            'nextCursor': null,
          });
        }),
      );
      final items = await api.applications(device, 'p1');
      expect(items.single.stage, DossierStage.draft);
      expect(items.single.sentAt, isNull);
      final sent = await api.move(
        device,
        'p1',
        items.single,
        DossierStage.sent,
        sentVia: 'PORTAL',
      );
      expect(sent.stage, DossierStage.sent);
      expect(sent.sentAt, isNotNull);
    },
  );

  test('the first interview round omits an invented previous round', () async {
    final api = LiveApi(
      server,
      client: MockClient((r) async {
        if (r.method == 'GET') {
          return json({
            'profileId': 'p1',
            'applicationId': 'a',
            'revision': row('a')['revision'],
            'notes': [],
            'events': [],
            'rounds': [],
            'nextRound': 1,
          });
        }
        final body = jsonDecode(r.body) as Json;
        expect(body['kind'], 'NEXT_ROUND');
        expect(
          body.containsKey('id') || body.containsKey('itemRevision'),
          isFalse,
        );
        return http.Response('', 204);
      }),
    );
    addTearDown(api.close);
    final data = await api.activity(device, 'p1', 'a');
    expect(data.nextRound?.title, 'Round 1');
    await api.saveActivity(
      device,
      'p1',
      'a',
      data.revision,
      data.nextRound,
      '',
      'first-interview-round',
      {'place': '', 'people': '', 'minutes': 0},
    );
  });

  group('read-only document API', () {
    test('document list scopes profile and decodes summaries', () async {
      var requests = 0;
      final api = LiveApi(
        server,
        client: MockClient((req) async {
          requests++;
          expect(req.method, 'GET');
          expect(req.followRedirects, false);
          expect(req.url.path, '/api/mobile/v1/applications/app-1/documents');
          expect(req.headers['authorization'], 'Bearer device-token');
          expect(req.url.queryParameters.length, 1);
          final profile = req.url.queryParameters['profileId'];
          if (profile == 'empty') return json({'items': []});
          expect(profile, 'profile /?');
          return json({
            'items': [
              documentRow('doc-1'),
              {
                ...documentRow('doc-2', 'COVER_LETTER'),
                'themeId': null,
                'writtenWith': null,
                'versionCount': 0,
                'trimmedCount': 0,
              },
            ],
          });
        }),
      );

      final documents = await api.documents(device, 'profile /?', 'app-1');
      expect(documents, hasLength(2));
      expect(documents.first.id, 'doc-1');
      expect(documents.first.kind, DocumentKind.resume);
      expect(documents.first.themeId, 'theme-1');
      expect(documents.first.writtenWith, 'model-1');
      expect(
        documents.first.updatedAt,
        DateTime.parse('2026-12-19T12:34:56.123Z').toLocal(),
      );
      expect(documents.first.revision, '2026-12-19T12:34:56.123Z');
      expect(documents.first.versionCount, 3);
      expect(documents.first.trimmedCount, 2);
      expect(documents.last.kind, DocumentKind.coverLetter);
      expect(documents.last.themeId, isNull);
      expect(documents.last.writtenWith, isNull);
      expect(documents.last.versionCount, 0);
      expect(documents.last.trimmedCount, 0);
      expect(() => documents.add(documents.first), throwsUnsupportedError);

      final empty = await api.documents(device, 'empty', 'app-1');
      expect(empty, isEmpty);
      expect(requests, 2);
    });

    test(
      'document detail distinguishes null content from empty unit arrays',
      () async {
        final api = LiveApi(
          server,
          client: MockClient((req) async {
            expect(req.method, 'GET');
            expect(req.headers['authorization'], 'Bearer device-token');
            expect(req.url.queryParameters, {'profileId': 'p1'});
            switch (req.url.path) {
              case '/api/mobile/v1/applications/app-1/documents/RESUME':
                return json({
                  ...documentRow('doc-resume'),
                  'units': null,
                  'trimmed': null,
                });
              case '/api/mobile/v1/applications/app-1/documents/COVER_LETTER':
                return json({
                  ...documentRow('doc-cover', 'COVER_LETTER'),
                  'units': [],
                  'trimmed': null,
                });
              default:
                fail('unexpected route: ${req.url.path}');
            }
          }),
        );

        final nullContent = await api.document(
          device,
          'p1',
          'app-1',
          DocumentKind.resume,
        );
        expect(nullContent.id, 'doc-resume');
        expect(nullContent.kind, DocumentKind.resume);
        expect(nullContent.revision, '2026-12-19T12:34:56.123Z');
        expect(nullContent.units, isNull);
        expect(nullContent.trimmed, isNull);

        final emptyContent = await api.document(
          device,
          'p1',
          'app-1',
          DocumentKind.coverLetter,
        );
        expect(emptyContent.kind, DocumentKind.coverLetter);
        expect(emptyContent.units, isNotNull);
        expect(emptyContent.units, isEmpty);
        expect(emptyContent.trimmed, isNull);
      },
    );

    test(
      'document detail decodes optional units and trimming entries',
      () async {
        final api = LiveApi(
          server,
          client: MockClient((req) async {
            expect(req.method, 'GET');
            expect(
              req.url.path,
              '/api/mobile/v1/applications/app-1/documents/EMAIL',
            );
            expect(req.url.queryParameters, {'profileId': 'p1'});
            expect(req.headers['authorization'], 'Bearer device-token');
            return json({
              ...documentRow('doc-email', 'EMAIL'),
              'units': [
                unitRow('plain'),
                {...unitRow('empty'), 'unverified': [], 'serves': []},
                {
                  ...unitRow('full'),
                  'unverified': ['Needs source'],
                  'serves': [
                    {
                      'line': 'Led a project',
                      'requirements': ['Led', 'Project'],
                    },
                    {'line': 'Mentored', 'requirements': []},
                  ],
                },
              ],
              'trimmed': [
                {
                  'kind': 'unit',
                  'unit': unitRow('removed'),
                  'index': 4,
                  'byHand': true,
                },
                {
                  'kind': 'bullets',
                  'unitId': 'plain',
                  'label': 'Highlights',
                  'lines': ['One', 'Two'],
                },
              ],
            });
          }),
        );

        final content = await api.document(
          device,
          'p1',
          'app-1',
          DocumentKind.email,
        );
        final plain = content.units![0];
        final empty = content.units![1];
        final full = content.units![2];
        expect(plain.unverified, isNull);
        expect(plain.serves, isNull);
        expect(empty.unverified, isNotNull);
        expect(empty.unverified, isEmpty);
        expect(empty.serves, isNotNull);
        expect(empty.serves, isEmpty);
        expect(full.unverified, ['Needs source']);
        expect(full.serves, hasLength(2));
        expect(full.serves![0].line, 'Led a project');
        expect(full.serves![0].requirements, ['Led', 'Project']);
        expect(full.serves![1].requirements, isEmpty);
        expect(() => content.units!.add(plain), throwsUnsupportedError);
        expect(
          () => full.serves!.add(full.serves!.first),
          throwsUnsupportedError,
        );

        final trimmedUnit = content.trimmed![0] as TrimmedUnit;
        expect(trimmedUnit.kind, 'unit');
        expect(trimmedUnit.unit.id, 'removed');
        expect(trimmedUnit.index, 4);
        expect(trimmedUnit.byHand, true);
        expect(trimmedUnit.lessRelevant, isNull);
        final bullets = content.trimmed![1] as TrimmedBullets;
        expect(bullets.kind, 'bullets');
        expect(bullets.unitId, 'plain');
        expect(bullets.label, 'Highlights');
        expect(bullets.lines, ['One', 'Two']);
      },
    );

    test('version list scopes document and decodes summaries', () async {
      final api = LiveApi(
        server,
        client: MockClient((req) async {
          expect(req.method, 'GET');
          expect(
            req.url.path,
            '/api/mobile/v1/applications/app-1/documents/COVER_LETTER/versions',
          );
          expect(req.url.queryParameters, {'profileId': 'p2'});
          expect(req.headers['authorization'], 'Bearer device-token');
          return json({
            'items': [
              {
                ...versionRow('v1', 'BEFORE_RESTORE'),
                'detail': '',
                'writtenWith': null,
              },
              versionRow('v2', 'BY_HAND'),
            ],
          });
        }),
      );

      final versions = await api.versions(
        device,
        'p2',
        'app-1',
        DocumentKind.coverLetter,
      );
      expect(versions, hasLength(2));
      expect(versions.first.id, 'v1');
      expect(versions.first.cause, VersionCause.beforeRestore);
      expect(versions.first.detail, isEmpty);
      expect(versions.first.writtenWith, isNull);
      expect(
        versions.first.createdAt,
        DateTime.parse('2026-12-18T09:30:00Z').toLocal(),
      );
      expect(versions.last.cause, VersionCause.byHand);
      expect(versions.last.writtenWith, 'model-1');
      expect(() => versions.add(versions.first), throwsUnsupportedError);
    });

    test('version detail encodes client-only paths and nullable units', () async {
      // This MockClient check is deliberately outside Next's narrower bridge
      // allowlist ([a-zA-Z0-9_-]); it is not an end-to-end routing test.
      const applicationId = 'app /?';
      const versionId = 'ver /?';
      const profile = 'profile /?';
      final api = LiveApi(
        server,
        client: MockClient((req) async {
          expect(req.method, 'GET');
          expect(req.followRedirects, false);
          expect(req.headers['authorization'], 'Bearer device-token');
          if (req.url.path ==
              '/api/mobile/v1/applications/app-1/documents/RESUME/versions/empty') {
            expect(req.url.queryParameters, {'profileId': 'p1'});
            return json({
              ...versionRow('empty'),
              'documentId': 'doc-resume',
              'kind': 'RESUME',
              'units': [],
            });
          }
          expect(
            req.url.path,
            '/api/mobile/v1/applications/app%20%2F%3F/documents/COVER_LETTER/versions/ver%20%2F%3F',
          );
          expect(req.url.queryParameters, {'profileId': profile});
          return json({
            ...versionRow(versionId, 'RESTORED'),
            'documentId': 'doc-cover',
            'kind': 'COVER_LETTER',
            'units': null,
          });
        }),
      );

      final detail = await api.version(
        device,
        profile,
        applicationId,
        DocumentKind.coverLetter,
        versionId,
      );
      expect(detail.id, versionId);
      expect(detail.cause, VersionCause.restored);
      expect(detail.documentId, 'doc-cover');
      expect(detail.kind, DocumentKind.coverLetter);
      expect(detail.units, isNull);

      final empty = await api.version(
        device,
        'p1',
        'app-1',
        DocumentKind.resume,
        'empty',
      );
      expect(empty.units, isNotNull);
      expect(empty.units, isEmpty);
    });
  });

  group('unit regeneration API', () {
    test(
      'start, compatible replay, and status use the exact public contract',
      () async {
        const profile = 'profile /?';
        const unitId = 'paragraph:1 & <x>';
        const revision = '2026-12-19T12:34:56.123Z';
        const key = 'stable-key-for-regeneration';
        var starts = 0;
        final api = LiveApi(
          server,
          client: MockClient((req) async {
            expect(req.followRedirects, false);
            expect(req.headers['authorization'], 'Bearer device-token');
            if (req.method == 'POST') {
              starts += 1;
              expect(
                req.url.path,
                '/api/mobile/v1/applications/app-1/documents/COVER_LETTER/regenerations',
              );
              expect(req.url.queryParameters, {'profileId': profile});
              expect(req.headers['Idempotency-Key'], key);
              expect(req.headers['content-type'], 'application/json');
              expect(jsonDecode(req.body), {
                'unitId': unitId,
                'expectedDocumentRevision': revision,
              });
              return http.Response.bytes(
                utf8.encode(jsonEncode(regenerationRow('RUNNING'))),
                starts == 1 ? 202 : 200,
                headers: starts == 1
                    ? const <String, String>{}
                    : {'Idempotency-Replayed': 'true'},
              );
            }

            expect(req.method, 'GET');
            expect(
              req.url.path,
              '/api/mobile/v1/applications/app-1/documents/COVER_LETTER/regenerations/job-1',
            );
            expect(req.url.queryParameters, {
              'profileId': profile,
              'unitId': unitId,
            });
            expect(req.url.queryParameters['unitId'], unitId);
            expect(req.body, isEmpty);
            expect(req.headers['Idempotency-Key'], isNull);
            return http.Response.bytes(
              utf8.encode(jsonEncode(regenerationRow('DONE'))),
              200,
            );
          }),
        );
        addTearDown(api.close);

        final accepted = await api.startRegeneration(
          device,
          profile,
          'app-1',
          RegenerationKind.coverLetter,
          unitId,
          revision,
          key,
        );
        final replayed = await api.startRegeneration(
          device,
          profile,
          'app-1',
          RegenerationKind.coverLetter,
          unitId,
          revision,
          key,
        );
        expect(accepted.status, RegenerationJobStatus.running);
        expect(replayed.jobId, accepted.jobId);
        expect(starts, 2);

        final done = await api.getRegenerationStatus(
          device,
          profile,
          'app-1',
          RegenerationKind.coverLetter,
          unitId,
          'job-1',
        );
        expect(done.status, RegenerationJobStatus.done);
        expect(done.outcome, RegenerationOutcome.rewritten);
        expect(done.jobRevision, '2026-12-19T12:35:56.123456789Z');
        expect(done.documentRevision, revision);
        expect(done.currentLatestVersion!.id, 'ver-1');
        expect(
          done.currentLatestVersion!.createdAt,
          DateTime.parse('2026-12-19T12:34:56.123Z').toLocal(),
        );
        expect(done.isConfirmedSuccess, isTrue);
      },
    );

    test(
      'malformed, unknown, and cross-scope projections fail closed',
      () async {
        final missing = regenerationRow()..remove('error');
        final unknownField = regenerationRow()..['input'] = {'from': 'secret'};
        final unknownNestedField = regenerationRow()
          ..['currentLatestVersion'] = {
            'id': 'ver-1',
            'createdAt': '2026-12-19T12:34:56.123Z',
            'text': 'secret',
          };
        final badStatus = regenerationRow('CANCELLED');
        final badOutcome = regenerationRow('DONE')..['outcome'] = 'unknown';
        final missingOutcome = regenerationRow('DONE')..['outcome'] = null;
        final badTimestamp = regenerationRow()..['jobRevision'] = 'yesterday';
        final wrongType = regenerationRow()..['retryable'] = 'false';

        for (final body in [
          missing,
          unknownField,
          unknownNestedField,
          badStatus,
          badOutcome,
          missingOutcome,
          badTimestamp,
          wrongType,
        ]) {
          expect(
            () => RegenerationProjection.fromJson(body),
            throwsA(isA<FormatException>()),
          );
        }

        final api = LiveApi(
          server,
          client: MockClient((req) async {
            return json({...regenerationRow('DONE'), 'jobId': 'another-job'});
          }),
        );
        addTearDown(api.close);
        await expectLater(
          api.getRegenerationStatus(
            device,
            'p1',
            'app-1',
            RegenerationKind.resume,
            'summary:1',
            'job-1',
          ),
          throwsA(isA<FormatException>()),
        );
      },
    );

    test(
      'unsupported units and unexpected start statuses make no valid start',
      () async {
        var requests = 0;
        final api = LiveApi(
          server,
          client: MockClient((req) async {
            requests += 1;
            return http.Response.bytes(
              utf8.encode(jsonEncode(regenerationRow())),
              201,
            );
          }),
        );
        addTearDown(api.close);

        expect(RegenerationKind.fromDocumentKind(DocumentKind.email), isNull);
        expect(RegenerationKind.coverLetter.allowsUnit('sender'), isFalse);
        expect(RegenerationKind.resume.allowsUnit('publication:1'), isFalse);
        expect(RegenerationKind.resume.allowsUnit('summary:1'), isTrue);
        await expectLater(
          api.startRegeneration(
            device,
            'p1',
            'app-1',
            RegenerationKind.coverLetter,
            'sender',
            '2026-12-19T12:34:56.123Z',
            'stable-key-for-regeneration',
          ),
          throwsA(isA<ArgumentError>()),
        );
        expect(requests, 0);
        await expectLater(
          api.startRegeneration(
            device,
            'p1',
            'app-1',
            RegenerationKind.resume,
            'summary:1',
            '2026-12-19T12:34:56.123Z',
            'stable-key-for-regeneration',
          ),
          throwsA(isA<LiveError>()),
        );
        expect(requests, 1);
      },
    );
  });
}
