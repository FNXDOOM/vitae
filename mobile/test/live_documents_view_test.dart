import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/data/pdf_style_store.dart';
import 'package:vitae_mobile/data/regeneration_attempt_store.dart';
import 'package:vitae_mobile/design/tokens.dart';
import 'package:vitae_mobile/features/live_documents_view.dart';
import 'package:vitae_mobile/features/pdf_proof.dart';

class FakePdfOutput extends PdfOutput {
  FakePdfOutput({this.count = 2});
  final int count;
  Uint8List? previewed, shared;
  String? filename;
  @override
  Stream<Uint8List> pages(Uint8List bytes) async* {
    previewed = bytes;
    for (var i = 0; i < count; i++) {
      yield base64Decode(
        'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=',
      );
    }
  }

  @override
  Future<void> share(Uint8List bytes, String filename) async {
    shared = bytes;
    this.filename = filename;
  }
}

const server = 'https://dossier.example';
late RegenerationAttemptStoreQueue regenerationQueue;

http.Response reply(Object body, [int status = 200]) =>
    http.Response.bytes(utf8.encode(jsonEncode(body)), status);

Map<String, dynamic> documentSummary([
  String id = 'doc-1',
  String kind = 'RESUME',
]) => {
  'id': id,
  'kind': kind,
  'themeId': null,
  'writtenWith': 'model-1',
  'updatedAt': '2026-12-19T12:34:56.123Z',
  'revision': '2026-12-19T12:34:56.123Z',
  'versionCount': 1,
  'trimmedCount': 0,
};

Map<String, dynamic> unit(String text, [String id = 'summary']) => {
  'id': id,
  'label': id == 'summary' ? 'Summary' : id,
  'text': text,
};

Map<String, dynamic> regenerationRow(
  String status, {
  bool outcomeUnknown = false,
}) => {
  'jobId': 'job-1',
  'status': status,
  'step': status == 'RUNNING' ? 'Rewriting' : null,
  'error': status == 'FAILED' ? 'Safe failure' : null,
  'jobRevision': '2026-12-19T12:35:56.123Z',
  'retryable': false,
  'outcomeUnknown': outcomeUnknown,
  'documentRevision': '2026-12-19T12:34:56.123Z',
  'currentLatestVersion': null,
  'outcome': status == 'DONE' ? 'rewritten' : null,
};

Map<String, dynamic> versionSummary([
  String id = 'v1',
  String cause = 'WRITTEN',
]) => {
  'id': id,
  'cause': cause,
  'detail': 'First draft',
  'writtenWith': 'model-1',
  'createdAt': '2026-12-18T09:30:00Z',
};

Widget viewerApp(
  LiveApi api, {
  PdfOutput? output,
  bool catalogOnly = false,
  String? writeRevision,
  bool parts = false,
  bool undoRewrite = false,
  bool restoreGroup = false,
  bool chat = false,
  String? askRevision,
  String? refineSetRevision,
  bool refineSetStatus = false,
  String? postingRevision,
  bool undoMessage = false,
  bool refineUnit = false,
  bool refineEmail = false,
  bool writeEmail = false,
  bool emailWritingStatus = false,
  String? aiRevision,
  String profile = 'p1',
  String applicationId = 'app-1',
  bool enabled = true,
  bool regenerationEnabled = false,
  bool regenerationStatusEnabled = true,
  bool documentAIStatusEnabled = true,
  bool documentAILookup = false,
  Device? device,
  RegenerationAttemptStore? regenerationStore,
}) {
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
    home: Scaffold(
      body: SingleChildScrollView(
        padding: const EdgeInsets.all(16),
        child: LiveDocumentsView(
          pdf: output != null,
          pdfOutput: output ?? const PdfOutput(),
          styles: catalogOnly || output != null,
          api: api,
          device: device ?? Device(Uri.parse(server), 'device-token'),
          profile: profile,
          applicationId: applicationId,
          writeRevision: writeRevision,
          parts: parts,
          undoRewrite: undoRewrite,
          restoreGroup: restoreGroup,
          chat: chat,
          askRevision: askRevision,
          refineSetRevision: refineSetRevision,
          refineSetStatus: refineSetStatus,
          postingRevision: postingRevision,
          undoMessage: undoMessage,
          refineUnit: refineUnit,
          refineEmail: refineEmail,
          emailAIStatus: refineEmail,
          writeEmail: writeEmail,
          emailWritingStatus: emailWritingStatus,
          generateRevision: aiRevision,
          refineRevision: aiRevision,
          enabled: enabled,
          regenerationEnabled: regenerationEnabled,
          regenerationStatusEnabled: regenerationStatusEnabled,
          documentAIStatusEnabled: documentAIStatusEnabled,
          documentAILookup: documentAILookup,
          regenerationStore:
              regenerationStore ??
              RegenerationAttemptStore(queue: regenerationQueue),
        ),
      ),
    ),
  );
}

Future<void> pumpUntilCondition(
  WidgetTester tester,
  bool Function() condition, {
  int maximumFrames = 50,
}) async {
  for (var frame = 0; frame < maximumFrames && !condition(); frame++) {
    await tester.pump(const Duration(milliseconds: 10));
  }
  expect(condition(), isTrue);
}

Future<void> pumpUntilFound(
  WidgetTester tester,
  Finder finder, {
  int maximumFrames = 50,
}) async {
  for (
    var frame = 0;
    frame < maximumFrames && finder.evaluate().isEmpty;
    frame++
  ) {
    await tester.pump(const Duration(milliseconds: 10));
  }
  expect(finder, findsOneWidget);
}

Future<void> pumpViewer(
  WidgetTester tester,
  MockClient client, {
  bool enabled = true,
  bool regenerationEnabled = false,
  Size size = const Size(390, 844),
}) async {
  await tester.binding.setSurfaceSize(size);
  addTearDown(() => tester.binding.setSurfaceSize(null));
  final api = LiveApi(server, client: client);
  addTearDown(api.close);
  await tester.pumpWidget(
    viewerApp(api, enabled: enabled, regenerationEnabled: regenerationEnabled),
  );
}

void main() {
  setUp(() {
    FlutterSecureStorage.setMockInitialValues({});
    regenerationQueue = RegenerationAttemptStoreQueue();
  });

  test(
    'PDF preferences stay within a paired document and require a complete catalogue match',
    () async {
      const catalog = (themes: {'mine': 'Personal'}, fonts: {'LORA': 'Lora'});
      const style = {'themeId': 'mine', 'bodyFont': 'LORA'};
      PdfStyleStore store({
        String origin = server,
        String pairing = 'device',
        String profile = 'profile',
        String application = 'application',
        String kind = 'RESUME',
        String document = 'doc',
      }) => PdfStyleStore(
        Device(Uri.parse(origin), 'token', deviceId: pairing),
        profile,
        application,
        DocumentSummary.fromJson(documentSummary(document, kind)),
      );
      await store().save(style, catalog);
      expect(await store().read(catalog), style);
      for (final other in [
        store(origin: 'https://other.example'),
        store(pairing: 'other'),
        store(profile: 'other'),
        store(application: 'other'),
        store(kind: 'COVER_LETTER'),
        store(document: 'other'),
      ]) {
        expect(await other.read(catalog), isNull);
      }
      expect(
        await store().read((themes: <String, String>{}, fonts: catalog.fonts)),
        isEmpty,
      );
      expect(
        () => store().save({'profileId': 'mine'}, catalog),
        throwsFormatException,
      );
      expect(await store().read(catalog), style);
      await store().forget();
      expect(await store().read(catalog), isNull);
    },
  );

  for (final scenario in [
    'share',
    'styled',
    'named letter',
    'catalog only',
    'letter',
    'email',
    'revoked',
    'oversized',
    'empty',
    'stale',
  ]) {
    testWidgets('PDF preview: $scenario', (tester) async {
      final (kind, label) = switch (scenario) {
        'letter' || 'named letter' => ('COVER_LETTER', 'Cover letter'),
        'email' => ('EMAIL', 'Email'),
        _ => ('RESUME', 'Resume'),
      };
      final document = documentSummary('doc-1', kind);
      final output = FakePdfOutput(
        count: scenario == 'oversized'
            ? 13
            : scenario == 'empty'
            ? 0
            : 2,
      );
      final device = Device(Uri.parse(server), 'token');
      final store = RegenerationAttemptStore(queue: regenerationQueue);
      var downloads = 0;
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          final path = request.url.path;
          if (path.endsWith('/documents')) {
            return reply({
              'items': [document],
            });
          }
          if (path.endsWith('/versions')) return reply({'items': []});
          if (path.endsWith('/pdf-styles')) {
            expect(scenario, isNot('catalog only'));
            expect(request.url.queryParameters, {'profileId': 'p1'});
            return reply({
              'themes': [
                {'id': 'mine', 'name': 'My theme'},
              ],
              'fonts': [
                {'id': 'LORA', 'name': 'Lora'},
                {'id': 'GEIST', 'name': 'Geist'},
              ],
            });
          }
          if (path.endsWith('/pdf')) {
            downloads++;
            expect(path, endsWith('/$kind/pdf'));
            expect(request.url.queryParameters, {
              'profileId': 'p1',
              'revision': documentSummary()['revision'],
              if (scenario == 'styled') ...{
                'themeId': 'mine',
                'headFont': 'LORA',
                'bodyFont': 'GEIST',
              },
            });
            expect(request.headers['Authorization'], 'Bearer token');
            return http.Response.bytes(
              ascii.encode('%PDF-1.7\n%%EOF\n'),
              scenario == 'stale' ? 409 : 200,
              headers: {
                'content-type': 'application/pdf',
                if (scenario == 'named letter')
                  'content-disposition':
                      "attachment; filename*=UTF-8''Forma%20%E2%80%93%20Letter.pdf",
                if (scenario == 'letter')
                  'content-disposition':
                      "attachment; filename*=UTF-8''..%2Fprivate.pdf",
              },
            );
          }
          return reply({
            ...document,
            'units': [unit('Saved summary')],
            'trimmed': null,
          });
        }),
      );
      addTearDown(api.close);
      await tester.binding.setSurfaceSize(const Size(360, 740));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      Widget app(bool enabled) => viewerApp(
        api,
        device: device,
        regenerationStore: store,
        output: enabled && scenario != 'catalog only' ? output : null,
        catalogOnly: scenario == 'catalog only',
      );
      await tester.pumpWidget(app(true));
      await tester.pumpAndSettle();
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
      expect(downloads, 0);
      if (scenario == 'email' || scenario == 'catalog only') {
        expect(find.text('Saved summary'), findsOneWidget);
        expect(find.text('PDF style'), findsNothing);
        expect(find.text('Preview PDF'), findsNothing);
        expect(find.text('Share PDF'), findsNothing);
        return;
      }
      if (scenario == 'styled') {
        await tester.tap(find.text('PDF style'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Cancel'));
        await tester.pumpAndSettle();
        expect(downloads, 0);
        await tester.tap(find.text('PDF style'));
        await tester.pumpAndSettle();
        for (final label in ['My theme', 'Lora', 'Geist']) {
          await tester.tap(
            find
                .text(label == 'My theme' ? 'Saved theme' : 'Theme default')
                .first,
          );
          await tester.pumpAndSettle();
          await tester.tap(find.text(label).last);
          await tester.pumpAndSettle();
        }
        await tester.tap(find.text('Preview style'));
      } else {
        await tester.tap(find.text('Preview PDF'));
      }
      await tester.pumpAndSettle();
      expect(downloads, 1);
      expect(output.shared, isNull);
      if (scenario == 'stale') {
        expect(output.previewed, isNull);
        expect(find.text('Saved summary'), findsOneWidget);
        return;
      }
      if (scenario == 'oversized' || scenario == 'empty') {
        expect(find.textContaining('Could not preview'), findsOneWidget);
        expect(
          tester
              .widget<IconButton>(
                find.widgetWithIcon(IconButton, Icons.ios_share_outlined),
              )
              .onPressed,
          isNull,
        );
        return;
      }
      expect(find.text('Page 1 of 2'), findsOneWidget);
      if (scenario == 'styled') {
        await tester.tap(find.text('Remember on this device'));
        await tester.pumpAndSettle();
        expect(find.text('Style remembered'), findsOneWidget);
      }
      await tester.tap(find.byTooltip('Next page'));
      await tester.pumpAndSettle();
      expect(find.text('Page 2 of 2'), findsOneWidget);
      if (scenario == 'revoked') {
        await tester.pumpWidget(app(false));
        await tester.pumpAndSettle();
        expect(find.textContaining('Document changed'), findsOneWidget);
        expect(find.byType(InteractiveViewer), findsNothing);
        expect(
          tester
              .widget<IconButton>(
                find.widgetWithIcon(IconButton, Icons.ios_share_outlined),
              )
              .onPressed,
          isNull,
        );
      } else {
        await tester.tap(find.byTooltip('Share PDF'));
        await tester.pumpAndSettle();
        expect(output.shared, same(output.previewed));
        expect(
          output.filename,
          scenario == 'named letter' ? 'Forma – Letter.pdf' : '$label.pdf',
        );
        expect(downloads, 1);
        if (scenario == 'styled') {
          await tester.pumpWidget(const SizedBox.shrink());
          await tester.pumpAndSettle();
          await tester.pumpWidget(app(true));
          await tester.pumpAndSettle();
          await tester.tap(find.text(label));
          await tester.pumpAndSettle();
          await tester.tap(find.text('PDF style'));
          await tester.pumpAndSettle();
          for (final name in ['My theme', 'Lora', 'Geist']) {
            expect(find.text(name), findsOneWidget);
          }
          await tester.tap(find.text('Forget style'));
          await tester.pumpAndSettle();
          await tester.tap(find.text('PDF style'));
          await tester.pumpAndSettle();
          expect(find.text('Saved theme'), findsOneWidget);
          expect(find.text('Theme default'), findsNWidgets(2));
          expect(find.text('Forget style'), findsNothing);
          expect(downloads, 1);
        }
      }
    });
  }

  testWidgets(
    'generation survives a viewer restart and checks status only on demand',
    (tester) async {
      const revision = '2026-12-18T11:00:00Z';
      var posts = 0;
      var gets = 0;
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          final path = request.url.path;
          if (request.method == 'POST') {
            posts++;
            expect(path, endsWith('/RESUME/ai'));
            expect(request.headers['Idempotency-Key'], isNotEmpty);
            expect(jsonDecode(request.body), {
              'operation': 'generate',
              'original': null,
              'expectedApplicationRevision': revision,
            });
            return reply({'jobId': 'job-1', 'status': 'RUNNING'}, 202);
          }
          if (path.endsWith('/ai/job-1')) {
            gets++;
            return reply({'jobId': 'job-1', 'status': 'DONE'});
          }
          if (path.endsWith('/documents')) {
            return reply({
              'items': [if (gets > 0) documentSummary()],
            });
          }
          if (path.endsWith('/versions')) return reply({'items': []});
          return reply({
            ...documentSummary(),
            'units': [unit('New resume')],
            'trimmed': null,
          });
        }),
      );
      addTearDown(api.close);
      final device = Device(Uri.parse(server), 'device-token');
      await tester.pumpWidget(
        viewerApp(api, device: device, aiRevision: revision),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Generate Resume'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Start'));
      await tester.pumpAndSettle();
      expect(posts, 1);
      await tester.pumpWidget(const SizedBox());
      await tester.pumpWidget(
        viewerApp(api, device: device, documentAIStatusEnabled: false),
      );
      await tester.pumpAndSettle();
      expect(find.textContaining('Status checks are disabled'), findsOneWidget);
      expect(find.text('Check status'), findsNothing);
      expect(gets, 0);
      await tester.pumpWidget(viewerApp(api, device: device));
      await tester.pumpAndSettle();
      expect(find.text('Generate Resume'), findsNothing);
      expect(gets, 0);
      await tester.tap(find.text('Check status'));
      await tester.pumpAndSettle();
      expect(gets, 1);
      expect(posts, 1);
      expect(find.text('Resume'), findsOneWidget);
      expect(find.text('Check status'), findsNothing);
    },
  );

  testWidgets(
    'lost start survives restart and missing receipt without resubmission',
    (tester) async {
      var posts = 0, lookups = 0;
      String? key;
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          if (r.method == 'POST') {
            posts++;
            key = r.headers['Idempotency-Key'];
            throw http.ClientException('Lost response');
          }
          if (r.url.path.endsWith('/RESUME/ai')) {
            expect(r.method, 'GET');
            expect(r.headers['Idempotency-Key'], key);
            expect(r.url.queryParameters, {'profileId': 'p1'});
            expect(r.body, isEmpty);
            if (++lookups == 1) return reply({}, 404);
            return reply({'jobId': 'recovered', 'status': 'RUNNING'});
          }
          if (r.url.path.endsWith('/ai/recovered')) {
            return reply({'jobId': 'recovered', 'status': 'DONE'});
          }
          return reply({'items': []});
        }),
      );
      addTearDown(api.close);
      final device = Device(Uri.parse(server), 'device-token');
      Future<void> tap(String label) async {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      await tester.pumpWidget(
        viewerApp(api, device: device, aiRevision: '2026-12-18T11:00:00Z'),
      );
      await tester.pumpAndSettle();
      await tap('Generate Resume');
      await tap('Start');
      expect(key, isNotEmpty);
      expect(find.text('Find request'), findsNothing);
      await tester.pumpWidget(const SizedBox());
      await tester.pumpWidget(
        viewerApp(api, device: device, documentAILookup: true),
      );
      await tester.pumpAndSettle();
      expect(lookups, 0);
      await tap('Find request');
      expect(find.textContaining('Status unavailable'), findsOneWidget);
      await tap('Find request');
      await tap('Check status');
      expect(find.text('Check status'), findsNothing);
      expect(lookups, 2);
      expect(posts, 1);
    },
  );

  test(
    'browser recovery records stay with the original session and application',
    () async {
      var session = 'web_0123456789abcdef0123456789abcdef';
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          expect(request.url.path, '/api/browser/v1/session');
          return reply({'id': session});
        }),
      );
      addTearDown(api.close);
      final original = await api.browserSession();
      final store = RegenerationAttemptStore(queue: regenerationQueue);
      RegenerationAttemptStore saved(
        Device device, [
        String profile = 'p1',
        String application = 'app-1',
      ]) => store.forDocuments(
        device: device,
        profile: profile,
        application: application,
      );
      final record = RegenerationAttemptRecord(
        scope: RegenerationAttemptScope.fromDevice(
          original,
          'p1',
          'app-1',
          RegenerationKind.resume,
          'generate',
        ),
        expectedDocumentRevision: '2026-12-19T13:34:56.123Z',
        idempotencyKey: 'browser-request-00001',
        jobId: null,
        phase: RegenerationAttemptPhase.starting,
      );
      await saved(original).create(record);
      expect(await saved(original, 'p2').readAll(), isEmpty);
      expect(await saved(original, 'p1', 'app-2').readAll(), isEmpty);
      expect(await store.forDocuments().readAll(), isEmpty);
      session = 'web_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';
      expect(await saved(await api.browserSession()).readAll(), isEmpty);
      await expectLater(
        saved(
          original,
        ).rejectDocumentStart(record, const LiveError('Unavailable', 503)),
        throwsStateError,
      );
      expect(
        (await saved(original).readAll()).single.sameAttempt(record),
        isTrue,
      );
      await saved(
        original,
      ).rejectDocumentStart(record, const LiveError('Stale', 409));
      expect(await saved(original).readAll(), isEmpty);
    },
  );

  testWidgets(
    'lost draft set response recovers without saving or reposting wording',
    (tester) async {
      const revision = '2026-12-19T13:34:56.123Z';
      final posts = <http.Request>[];
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          if (r.url.path.endsWith('/documents')) {
            return reply({
              'items': [documentSummary(), documentSummary('doc-2', 'EMAIL')],
            });
          }
          expect(r.url.path, endsWith('/app-1/document-chat/changes'));
          if (r.method == 'POST') {
            posts.add(r);
            throw http.ClientException('Lost response');
          }
          expect(r.method, 'GET');
          expect(r.body, isEmpty);
          expect(
            r.headers['Idempotency-Key'],
            posts.single.headers['Idempotency-Key'],
          );
          return reply({'jobId': 'job_set_123', 'status': 'DONE'});
        }),
      );
      addTearDown(api.close);
      Future<void> tap(String label) async {
        await tester.ensureVisible(find.text(label));
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      final device = Device(Uri.parse(server), 'device-token');
      await tester.pumpWidget(
        viewerApp(
          api,
          device: device,
          chat: true,
          documentAILookup: true,
          refineSetStatus: true,
          refineSetRevision: revision,
        ),
      );
      await tester.pumpAndSettle();
      await tap('Refine drafts together');
      await tap('Cancel');
      expect(posts, isEmpty);
      await tap('Refine drafts together');
      await tester.enterText(find.byType(TextField), 'Private instruction');
      await tap('Start');
      expect(jsonDecode(posts.single.body), {
        'expectedApplicationRevision': revision,
        'text': 'Private instruction',
        'confirm': true,
        'originals': {
          'RESUME': {'id': 'doc-1', 'revision': documentSummary()['revision']},
          'EMAIL': {'id': 'doc-2', 'revision': documentSummary()['revision']},
        },
      });
      final store = RegenerationAttemptStore(
        queue: regenerationQueue,
      ).forDocuments();
      expect(
        jsonEncode((await store.readAll()).single.toJson()),
        isNot(contains('Private instruction')),
      );
      await tester.pumpWidget(const SizedBox());
      await tester.pumpWidget(
        viewerApp(api, documentAILookup: true, refineSetStatus: true),
      );
      await tester.pumpAndSettle();
      expect(find.text('Refine drafts together'), findsNothing);
      expect(find.text('Find request'), findsNothing);
      await tester.pumpWidget(
        viewerApp(
          api,
          device: device,
          documentAILookup: true,
          refineSetStatus: true,
        ),
      );
      await tester.pumpAndSettle();
      await tap('Find request');
      expect(await store.readAll(), isEmpty);
      expect(posts, hasLength(1));
    },
  );

  testWidgets('Ask recovers only the original job after viewer restart', (
    tester,
  ) async {
    const revision = '2026-12-19T13:34:56.123Z';
    final posts = <http.Request>[];
    var checks = 0;
    final api = LiveApi(
      server,
      client: MockClient((r) async {
        if (r.url.path.endsWith('/documents')) return reply({'items': []});
        expect(r.url.path, endsWith('/app-1/document-chat/questions'));
        expect(r.url.queryParameters, {'profileId': 'p1'});
        if (r.method == 'POST') {
          posts.add(r);
          throw http.ClientException('Lost response');
        }
        expect(r.method, 'GET');
        expect(r.body, isEmpty);
        expect(
          r.headers['Idempotency-Key'],
          posts.single.headers['Idempotency-Key'],
        );
        checks++;
        return reply({
          'jobId': checks == 2 ? 'other' : 'original',
          'status': checks == 1 ? 'RUNNING' : 'DONE',
        });
      }),
    );
    addTearDown(api.close);
    final device = Device(Uri.parse(server), 'device-token');
    Future<void> tap(String label) async {
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
    }

    await tester.pumpWidget(
      viewerApp(
        api,
        device: device,
        chat: true,
        askRevision: revision,
        documentAILookup: true,
      ),
    );
    await tester.pumpAndSettle();
    await tap('Ask about this job');
    await tester.enterText(find.byType(TextField), 'Which skill is missing?');
    await tap('Ask');
    expect(jsonDecode(posts.single.body), {
      'expectedApplicationRevision': revision,
      'text': 'Which skill is missing?',
    });
    final store = RegenerationAttemptStore(
      queue: regenerationQueue,
    ).forDocuments();
    expect(
      jsonEncode((await store.readAll()).single.toJson()),
      isNot(contains('Which skill')),
    );
    await tester.pumpWidget(const SizedBox());
    await tester.pumpWidget(
      viewerApp(api, device: device, documentAILookup: true),
    );
    await tester.pumpAndSettle();
    expect(checks, 0);
    await tap('Find request');
    await tap('Check status');
    expect((await store.readAll()).single.jobId, 'original');
    await tap('Check status');
    expect(await store.readAll(), isEmpty);
    expect(posts, hasLength(1));
    expect(checks, 3);
  });

  testWidgets(
    'posting retry keeps the body and key and opens the conversation',
    (tester) async {
      final posts = <http.Request>[];
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          if (r.method == 'POST') {
            expect(r.url.path, endsWith('/app-1/document-chat/posting'));
            posts.add(r);
            if (posts.length == 1) throw http.ClientException('Lost reply');
            return http.Response('', 204);
          }
          return reply({'items': []});
        }),
      );
      addTearDown(api.close);
      await tester.pumpWidget(
        viewerApp(api, chat: true, postingRevision: '2026-12-19T13:34:56.123Z'),
      );
      await tester.pumpAndSettle();
      Future<void> tap(String label) async {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      await tap('Message about posting');
      await tester.enterText(find.byType(TextField), 'Which document?');
      await tap('Save message');
      expect(tester.widget<TextField>(find.byType(TextField)).readOnly, isTrue);
      await tap('Retry message');
      expect(posts, hasLength(2));
      expect(posts.first.bodyBytes, posts.last.bodyBytes);
      expect(posts.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        posts.first.headers['Idempotency-Key'],
        posts.last.headers['Idempotency-Key'],
      );
      expect(find.byType(AlertDialog), findsNothing);
      expect(find.byType(BackButton), findsOneWidget);
    },
  );

  testWidgets('a rejected new question does not leave a phantom pending job', (
    tester,
  ) async {
    final api = LiveApi(
      server,
      client: MockClient((r) async {
        if (r.method == 'POST') return reply({}, 409);
        return reply({'items': []});
      }),
    );
    addTearDown(api.close);
    await tester.pumpWidget(
      viewerApp(
        api,
        chat: true,
        askRevision: '2026-12-19T13:34:56.123Z',
        documentAILookup: true,
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Ask about this job'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'What is missing?');
    await tester.tap(find.text('Ask'));
    await tester.pumpAndSettle();
    expect(find.text('Find request'), findsNothing);
    expect(
      await RegenerationAttemptStore(
        queue: regenerationQueue,
      ).forDocuments().readAll(),
      isEmpty,
    );
    expect(find.textContaining('Refresh'), findsOneWidget);
  });

  testWidgets(
    'email writing requires confirmation and recovers on a read-only reopen',
    (tester) async {
      const revision = '2026-12-18T11:00:00Z';
      final device = Device(Uri.parse(server), 'device-token');
      final posts = <http.Request>[];
      var gets = 0;
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          if (r.method == 'POST') {
            posts.add(r);
            throw http.ClientException('Lost start');
          }
          if (r.url.path.endsWith('/EMAIL/ai')) {
            gets++;
            expect(
              r.headers['Idempotency-Key'],
              posts.single.headers['Idempotency-Key'],
            );
            return reply({'jobId': 'job_mail_fixture', 'status': 'DONE'});
          }
          if (r.url.path.endsWith('/documents')) {
            return reply({
              'items': [if (gets > 0) documentSummary('email-1', 'EMAIL')],
            });
          }
          if (r.url.path.endsWith('/versions')) return reply({'items': []});
          return reply({
            ...documentSummary('email-1', 'EMAIL'),
            'units': [
              unit('', 'to'),
              unit('Subject', 'subject'),
              unit('Body', 'body'),
            ],
            'trimmed': null,
          });
        }),
      );
      addTearDown(api.close);
      Future<void> open({bool enabled = false, bool status = true}) async {
        await tester.pumpWidget(
          viewerApp(
            api,
            device: device,
            aiRevision: enabled ? revision : null,
            writeEmail: enabled,
            emailWritingStatus: status,
            documentAILookup: true,
          ),
        );
        await tester.pumpAndSettle();
      }

      Future<void> tap(String text) async {
        await tester.ensureVisible(find.text(text));
        await tester.tap(find.text(text));
        await tester.pumpAndSettle();
      }

      await open(enabled: true, status: false);
      expect(find.text('Write email'), findsNothing);
      await open(enabled: true);
      await tap('Write email');
      expect(find.textContaining('No email will be sent'), findsOneWidget);
      await tap('Cancel');
      expect(posts, isEmpty);
      await tap('Write email');
      await tap('Start');
      expect(jsonDecode(posts.single.body), {
        'operation': 'writeEmail',
        'original': null,
        'expectedApplicationRevision': revision,
      });
      await tester.pumpWidget(const SizedBox());
      await open(status: false);
      expect(find.text('Find request'), findsNothing);
      await open();
      await tap('Find request');
      expect(gets, 1);
      expect(posts, hasLength(1));
      expect(find.text('Email'), findsOneWidget);
      expect(find.text('Write email'), findsNothing);
    },
  );

  testWidgets('email refinement excludes recipients and finds a lost request', (
    tester,
  ) async {
    const rev = '2026-12-19T13:34:56.123Z';
    final email = documentSummary('mail-1', 'EMAIL');
    final pairing = Device(Uri.parse(server), 'device-token');
    final posts = <http.Request>[];
    var checks = 0;
    final api = LiveApi(
      server,
      client: MockClient((r) async {
        if (r.url.path.endsWith('/documents')) {
          return reply({
            'items': [email],
          });
        }
        if (r.url.path.endsWith('/versions')) return reply({'items': []});
        if (r.url.path.endsWith('/EMAIL/ai')) {
          if (r.method == 'POST') {
            posts.add(r);
            throw http.ClientException('Lost acknowledgement');
          }
          checks++;
          expect(
            r.headers['Idempotency-Key'],
            posts.single.headers['Idempotency-Key'],
          );
          return reply({'status': 'DONE', 'jobId': 'job_mail_test'});
        }
        return reply({
          ...email,
          'units': [
            unit('private@example.invalid', 'to'),
            unit(checks == 0 ? 'Hello' : 'Updated subject', 'subject'),
            unit('Dear team', 'body'),
          ],
          'trimmed': null,
        });
      }),
    );
    addTearDown(api.close);
    Future<void> tap(String label) async {
      final control = find.text(label).first;
      await tester.ensureVisible(control);
      await tester.tap(control);
      await tester.pumpAndSettle();
    }

    Future<void> open(bool enabled) async {
      await tester.pumpWidget(
        viewerApp(
          api,
          aiRevision: rev,
          refineUnit: true,
          refineEmail: enabled,
          device: pairing,
          documentAILookup: true,
        ),
      );
      await tester.pumpAndSettle();
      if (find.text('Hello').evaluate().isEmpty) await tap('Email');
    }

    await open(false);
    expect(find.text('Refine this part'), findsNothing);
    expect(find.text('Refine with AI'), findsNothing);
    await open(true);
    expect(find.text('Refine this part'), findsNWidgets(2));
    await tap('Refine with AI');
    expect(find.textContaining('No email will be sent.'), findsOneWidget);
    await tap('Cancel');
    await tap('Refine this part');
    await tester.enterText(find.byType(TextField), 'Shorten the subject');
    await tap('Start');
    expect(jsonDecode(posts.single.body)['targetUnitId'], 'subject');
    expect(posts.single.body, isNot(contains('private@example.invalid')));
    await tester.pumpWidget(const SizedBox());
    await open(true);
    await tap('Find request');
    expect(checks, 1);
    expect(posts, hasLength(1));
    expect(find.text('Find request'), findsNothing);
    await tester.pumpWidget(
      viewerApp(
        api,
        aiRevision: '2026-12-19T14:34:56.123Z',
        refineUnit: true,
        refineEmail: true,
        device: pairing,
        documentAILookup: true,
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Updated subject'), findsOneWidget);
  });

  testWidgets('targeted refinement confirms one stored part and guards scope', (
    tester,
  ) async {
    const rev = '2026-12-19T13:34:56.123Z';
    final posts = <http.Request>[];
    final api = LiveApi(
      server,
      client: MockClient((r) async {
        if (r.method == 'POST') {
          posts.add(r);
          return reply({'jobId': 'job-1', 'status': 'QUEUED'}, 202);
        }
        if (r.url.path.endsWith('/documents')) {
          return reply({
            'items': [documentSummary()],
          });
        }
        if (r.url.path.endsWith('/versions')) return reply({'items': []});
        return reply({
          ...documentSummary(),
          'units': [
            unit('Old summary'),
            unit('Private text', 'custom-entry:award'),
            unit('Handwritten', 'publication:p'),
          ],
          'trimmed': null,
        });
      }),
    );
    addTearDown(api.close);
    Future<void> tap(String label) async {
      await tester.ensureVisible(find.text(label));
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
    }

    Future<void> open(String profile, bool enabled) async {
      await tester.pumpWidget(
        viewerApp(api, aiRevision: rev, profile: profile, refineUnit: enabled),
      );
      await tester.pumpAndSettle();
      if (find.text('Old summary').evaluate().isEmpty) await tap('Resume');
    }

    await open('p1', false);
    expect(find.text('Refine this part'), findsNothing);
    await open('p1', true);
    expect(find.text('Refine this part'), findsOneWidget);
    await tap('Refine this part');
    expect(find.text('Refine Summary?'), findsOneWidget);
    await tester.enterText(find.byType(TextField), 'Discard me');
    await tester.pumpWidget(
      viewerApp(api, aiRevision: rev, profile: 'p2', refineUnit: true),
    );
    await tester.pumpAndSettle();
    await tap('Start');
    expect(posts, isEmpty);
    await open('p2', true);
    await tap('Refine this part');
    await tester.enterText(find.byType(TextField), '  Shorten this summary  ');
    await tap('Start');
    expect(posts, hasLength(1));
    expect(posts.single.url.queryParameters, {'profileId': 'p2'});
    expect(posts.single.headers['Idempotency-Key'], isNotEmpty);
    expect(jsonDecode(posts.single.body), {
      'operation': 'refineUnit',
      'targetUnitId': 'summary',
      'expectedApplicationRevision': rev,
      'original': {'id': 'doc-1', 'revision': documentSummary()['revision']},
      'request': 'Shorten this summary',
    });
    expect(find.text('Check status'), findsOneWidget);
  });

  for (final action in [
    'Put back',
    'Leave out',
    'Leave out default',
    'Undo rewrite',
    'Add paragraph',
    'Move down',
  ]) {
    testWidgets('draft parts: $action preserves the exact retry', (
      tester,
    ) async {
      final posts = <http.Request>[];
      final implicit = action == 'Leave out default';
      final undo = action == 'Undo rewrite';
      final letter =
          implicit || action == 'Add paragraph' || action == 'Move down';
      final heading = letter ? 'Cover letter' : 'Resume';
      final summary = {
        ...documentSummary('doc-1', letter ? 'COVER_LETTER' : 'RESUME'),
        'trimmedCount': 1,
      };
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          if (request.method == 'POST') {
            posts.add(request);
            if (posts.length == 1) return reply({}, 408);
            return reply({'applied': true});
          }
          if (request.url.path.endsWith('/documents')) {
            return reply({
              'items': [summary],
            });
          }
          if (request.url.path.endsWith('/versions')) {
            return reply({
              'items': [versionSummary()],
            });
          }
          expect(request.url.queryParameters[undo ? 'undo' : 'parts'], 'true');
          expect(request.url.queryParameters[undo ? 'parts' : 'undo'], isNull);
          return reply({
            ...summary,
            if (undo && posts.length < 2) 'undoRewrites': {'summary': 'job-1'},
            if (!undo)
              'parts': {
                'moves': {
                  if (letter) 'paragraph:a': ['later'],
                },
                if (implicit)
                  'defaults': [
                    {...unit('Example Co', 'recipient'), 'label': 'Recipient'},
                  ],
              },
            'units': letter
                ? [unit('First', 'paragraph:a'), unit('Last', 'paragraph:b')]
                : [
                    unit(
                      undo && posts.length == 2 ? 'Previous summary' : 'One',
                    ),
                  ],
            'trimmed': [
              {
                'kind': 'bullets',
                'unitId': 'summary',
                'label': 'Summary',
                'lines': ['Earlier'],
              },
            ],
          });
        }),
      );
      addTearDown(api.close);
      const revision = '2026-12-18T11:00:00Z';
      await tester.pumpWidget(
        viewerApp(
          api,
          writeRevision: revision,
          parts: !undo,
          undoRewrite: undo,
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(String label) async {
        final target = label == 'Leave out default'
            ? find.text('Leave out').last
            : find.text(label).first;
        await tester.ensureVisible(target);
        await tester.tap(target);
        await tester.pumpAndSettle();
      }

      await tap(heading);
      if (implicit) await tap('Letter defaults');
      if (letter) expect(find.text('Move up'), findsNothing);
      if (action == 'Put back') await tap('Left out (1)');
      await tap(action);
      await tap('Cancel');
      expect(posts, isEmpty);
      await tap(action);
      if (action == 'Add paragraph') {
        await tester.enterText(
          find.byType(TextFormField),
          'New paragraph text',
        );
        await tester.pump();
        await tap('Save paragraph');
      } else {
        await tap('Confirm change');
      }
      expect(posts, hasLength(1));
      await tap('Retry save');
      expect(posts, hasLength(2));
      expect(posts.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        posts.first.headers['Idempotency-Key'],
        posts.last.headers['Idempotency-Key'],
      );
      expect(posts.first.bodyBytes, posts.last.bodyBytes);
      if (undo) {
        expect(find.text('Undo rewrite'), findsNothing);
        expect(find.text('Previous summary'), findsOneWidget);
      }
      expect(jsonDecode(posts.first.body)['change'], switch (action) {
        'Undo rewrite' => {
          'operation': 'undoRewrite',
          'unitId': 'summary',
          'jobId': 'job-1',
        },
        'Put back' => {'operation': 'putBack', 'index': 0, 'unitId': 'summary'},
        'Leave out' => {'operation': 'leaveOut', 'unitId': 'summary'},
        'Leave out default' => {
          'operation': 'leaveOut',
          'unitId': 'recipient',
          'expected': 'Example Co',
        },
        'Add paragraph' => {
          'operation': 'addParagraph',
          'unitId': 'greeting',
          'text': 'New paragraph text',
        },
        _ => {
          'operation': 'move',
          'unitId': 'paragraph:a',
          'direction': 'later',
        },
      });
    });
  }

  testWidgets(
    'group restore confirms all previous versions and retries once with identical scope',
    (tester) async {
      final posts = <http.Request>[];
      var reads = 0;
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          if (r.method == 'POST') {
            posts.add(r);
            return posts.length == 1
                ? reply({}, 502)
                : reply({'applied': true});
          }
          if (r.url.path.endsWith('/documents')) {
            reads++;
            return reply({
              'items': [
                for (final kind in ['RESUME', 'COVER_LETTER'])
                  {...documentSummary('doc-$kind', kind), 'versionCount': 2},
              ],
            });
          }
          final kind = r.url.pathSegments.reversed.elementAt(1);
          return reply({
            'items': [
              {
                ...versionSummary('$kind-new', 'REFINED'),
                'createdAt': kind == 'RESUME'
                    ? '2026-12-20T09:30:00Z'
                    : '2026-12-20T09:30:03Z',
              },
              versionSummary('$kind-old'),
            ],
          });
        }),
      );
      addTearDown(api.close);
      const revision = '2026-12-21T09:00:00Z';
      Future<void> tap(String text) async {
        await tester.tap(find.text(text));
        await tester.pumpAndSettle();
      }

      await tester.pumpWidget(viewerApp(api, restoreGroup: true));
      await tester.pumpAndSettle();
      expect(find.text('Document history'), findsNothing);
      await tester.pumpWidget(
        viewerApp(api, restoreGroup: true, writeRevision: revision),
      );
      await tester.pumpAndSettle();
      await tap('Document history');
      expect(find.text('Resume v2 · Cover letter v2'), findsOneWidget);
      await tap('Go back to this');
      expect(find.textContaining('Resume v1\nCover letter v1'), findsOneWidget);
      await tap('Cancel');
      await tap('Undo latest change');
      expect(posts, isEmpty);
      await tap('Confirm restore');
      await tap('Retry restore');
      expect(posts, hasLength(2));
      expect(
        posts.first.url.path,
        '/api/mobile/v1/applications/app-1/document-restore',
      );
      expect(posts.first.url.query, 'profileId=p1');
      expect(posts.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        posts.first.headers['Idempotency-Key'],
        posts.last.headers['Idempotency-Key'],
      );
      expect(posts.first.bodyBytes, posts.last.bodyBytes);
      expect(jsonDecode(posts.first.body), {
        'expectedApplicationRevision': revision,
        'documents': [
          for (final kind in ['RESUME', 'COVER_LETTER'])
            {
              'kind': kind,
              'documentId': 'doc-$kind',
              'expectedDocumentRevision': documentSummary()['revision'],
              'expectedLatestVersionId': '$kind-new',
              'versionId': '$kind-old',
            },
        ],
      });
      expect(reads, 3);
    },
  );

  testWidgets(
    'document conversation pages, confirms tone and retries the same undo',
    (tester) async {
      final posts = <http.Request>[];
      final replyData = {
        'id': 'reply',
        'role': 'AI',
        'text': 'Reworded the opening.',
        'undone': false,
        'createdAt': '2026-12-20T09:30:00Z',
        'undoRevision': 'a' * 64,
        'documents': ['RESUME', 'COVER_LETTER'],
        'tone': 'FORMAL',
        'previousTone': 'WARM',
      };
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          if (r.method == 'POST') {
            posts.add(r);
            return posts.length == 1 ? reply({}, 408) : http.Response('', 204);
          }
          if (r.url.path.endsWith('/documents')) {
            return reply({
              'items': [documentSummary()],
            });
          }
          expect(r.url.path, '/api/mobile/v1/applications/app-1/document-chat');
          if (r.url.queryParameters['before'] == 'reply') {
            return reply({
              'items': [
                {
                  'id': 'user',
                  'text': 'Change the opening.',
                  'role': 'USER',
                  'createdAt': '2026-12-20T09:29:00Z',
                  'undone': false,
                },
              ],
            });
          }
          return reply({
            'items': [replyData],
            'before': 'reply',
          });
        }),
      );
      addTearDown(api.close);
      Future<void> tap(String label) async {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }

      await tester.pumpWidget(viewerApp(api, chat: true));
      await tester.pumpAndSettle();
      await tap('Document conversation');
      expect(find.text('Undo reply'), findsNothing);
      await tap('Older messages');
      expect(find.text('Change the opening.'), findsOneWidget);
      await tap('Newer messages');
      await tester.pageBack();
      await tester.pumpAndSettle();
      await tester.pumpWidget(
        viewerApp(
          api,
          chat: true,
          undoMessage: true,
          writeRevision: '2026-12-21T09:00:00Z',
        ),
      );
      await tester.pumpAndSettle();
      await tap('Document conversation');
      await tap('Undo reply');
      expect(find.textContaining('FORMAL → WARM'), findsOneWidget);
      await tap('Cancel');
      expect(posts, isEmpty);
      await tap('Undo reply');
      await tap('Confirm undo');
      await tap('Retry undo');
      expect(posts, hasLength(2));
      expect(posts.first.bodyBytes, posts.last.bodyBytes);
      expect(jsonDecode(posts.first.body), {
        'messageId': 'reply',
        'revision': 'a' * 64,
        'confirm': true,
      });
      expect(posts.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        posts.first.headers['Idempotency-Key'],
        posts.last.headers['Idempotency-Key'],
      );
      expect(find.text('Resume'), findsOneWidget);
    },
  );

  testWidgets('group restore refuses a confirmation after a profile switch', (
    tester,
  ) async {
    var posts = 0;
    final api = LiveApi(
      server,
      client: MockClient((r) async {
        if (r.method == 'POST') posts++;
        if (r.url.path.endsWith('/documents')) {
          return reply({
            'items': [
              {...documentSummary(), 'versionCount': 2},
            ],
          });
        }
        return reply({
          'items': [
            {
              ...versionSummary('new', 'REFINED'),
              'createdAt': '2026-12-20T09:30:00Z',
            },
            versionSummary('old'),
          ],
        });
      }),
    );
    addTearDown(api.close);
    const revision = '2026-12-21T09:00:00Z';
    await tester.pumpWidget(viewerApp(api, writeRevision: revision));
    await tester.pumpAndSettle();
    expect(find.text('Document history'), findsNothing);
    await tester.pumpWidget(
      viewerApp(api, restoreGroup: true, writeRevision: revision),
    );
    await tester.pumpAndSettle();
    for (final label in ['Document history', 'Undo latest change']) {
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
    }
    await tester.pumpWidget(
      viewerApp(
        api,
        restoreGroup: true,
        writeRevision: revision,
        profile: 'p2',
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Confirm restore'));
    await tester.pumpAndSettle();
    expect(posts, 0);
  });

  testWidgets('edits with an identical retry and confirms restore', (
    tester,
  ) async {
    final posts = <http.Request>[];
    var saved = 'Current';
    final client = MockClient((request) async {
      final path = request.url.path;
      if (request.method == 'POST') {
        posts.add(request);
        if (posts.length == 1) return reply({}, 502);
        saved = posts.length == 2 ? 'Edited 東京' : 'Original';
        return reply({'applied': true});
      }
      if (path.endsWith('/documents')) {
        return reply({
          'items': [documentSummary()],
        });
      }
      if (path.endsWith('/versions')) {
        return reply({
          'items': [versionSummary()],
        });
      }
      if (path.endsWith('/versions/v1')) {
        return reply({
          ...versionSummary(),
          'documentId': 'doc-1',
          'kind': 'RESUME',
          'units': [unit('Original')],
        });
      }
      return reply({
        ...documentSummary(),
        'units': [unit(saved)],
        'trimmed': null,
      });
    });
    final api = LiveApi(server, client: client);
    addTearDown(api.close);
    const revision = '2026-12-18T11:00:00Z';
    await tester.pumpWidget(viewerApp(api, writeRevision: revision));
    await tester.pumpAndSettle();
    Future<void> tap(String label) async {
      await tester.ensureVisible(find.text(label));
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
    }

    await tap('Resume');
    expect(find.text('Leave out'), findsNothing);
    await tap('Edit');
    await tester.enterText(find.byType(TextFormField), 'Edited 東京');
    await tester.pump();
    await tap('Save');
    await tap('Retry save');
    expect(find.text('Edited 東京'), findsOneWidget);
    expect(
      posts[0].url.path,
      '/api/mobile/v1/applications/app-1/documents/RESUME/changes',
    );
    expect(posts[0].url.query, 'profileId=p1');
    expect(posts[0].headers['Idempotency-Key'], isNotEmpty);
    expect(
      posts[0].headers['Idempotency-Key'],
      posts[1].headers['Idempotency-Key'],
    );
    expect(posts[0].bodyBytes, posts[1].bodyBytes);
    expect(jsonDecode(utf8.decode(posts.first.bodyBytes)), {
      'documentId': 'doc-1',
      'expectedApplicationRevision': revision,
      'expectedDocumentRevision': documentSummary()['revision'],
      'expectedLatestVersionId': 'v1',
      'change': {
        'operation': 'edit',
        'unitId': 'summary',
        'expected': 'Current',
        'text': 'Edited 東京',
      },
    });
    await tap('Written');
    await tap('Restore version');
    expect(posts, hasLength(2));
    await tap('Confirm restore');
    expect(posts, hasLength(3));
    expect(jsonDecode(posts.last.body)['change'], {
      'operation': 'restore',
      'versionId': 'v1',
    });
    expect(
      posts.first.headers['Idempotency-Key'],
      isNot(posts.last.headers['Idempotency-Key']),
    );
    expect(find.text('Original'), findsWidgets);
  });

  testWidgets('conflicting edits keep the draft until explicitly discarded', (
    tester,
  ) async {
    var writes = 0;
    final api = LiveApi(
      server,
      client: MockClient((request) async {
        if (request.method == 'POST') {
          writes++;
          return reply({}, 409);
        }
        if (request.url.path.endsWith('/documents')) {
          return reply({
            'items': [documentSummary()],
          });
        }
        if (request.url.path.endsWith('/versions')) {
          return reply({
            'items': [versionSummary()],
          });
        }
        return reply({
          ...documentSummary(),
          'units': [unit('Saved')],
          'trimmed': null,
        });
      }),
    );
    addTearDown(api.close);
    await tester.binding.setSurfaceSize(const Size(320, 760));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      viewerApp(api, writeRevision: '2026-12-18T11:00:00Z'),
    );
    await tester.pumpAndSettle();
    Future<void> tap(String label) async {
      await tester.ensureVisible(find.text(label));
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
    }

    await tap('Resume');
    await tap('Edit');
    await tester.enterText(find.byType(TextFormField), 'Keep this draft');
    await tester.pump();
    await tap('Save');
    expect(find.text('Retry save'), findsNothing);
    await tap('Reload');
    await tap('Keep open');
    expect(find.text('Keep this draft'), findsOneWidget);
    await tap('Reload');
    await tap('Discard');
    expect(find.text('Keep this draft'), findsNothing);
    expect(writes, 1);
  });

  testWidgets('reads summaries, document units, and version detail', (
    tester,
  ) async {
    final paths = <String>[];
    final client = MockClient((request) async {
      paths.add(request.url.path);
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          return reply({
            'items': [documentSummary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          return reply({
            ...documentSummary(),
            'units': [unit('Current summary')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
          return reply({
            'items': [versionSummary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions/v1':
          return reply({
            ...versionSummary(),
            'documentId': 'doc-1',
            'kind': 'RESUME',
            'units': [unit('Old summary')],
          });
        default:
          return reply({'error': 'not found'}, 404);
      }
    });
    await pumpViewer(tester, client);
    await tester.pumpAndSettle();

    expect(find.text('Resume'), findsOneWidget);
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    expect(find.text('Current summary'), findsOneWidget);
    expect(find.text('Version history'), findsOneWidget);

    await tester.tap(find.text('Written'));
    await tester.pumpAndSettle();
    expect(find.text('Old summary'), findsOneWidget);
    expect(find.text('Edit'), findsNothing);
    expect(find.text('Restore version'), findsNothing);
    expect(
      find.text('Read-only history. Restore remains in the web app.'),
      findsOneWidget,
    );
    expect(
      paths,
      containsAll([
        '/api/mobile/v1/applications/app-1/documents',
        '/api/mobile/v1/applications/app-1/documents/RESUME',
        '/api/mobile/v1/applications/app-1/documents/RESUME/versions',
        '/api/mobile/v1/applications/app-1/documents/RESUME/versions/v1',
      ]),
    );
  });

  testWidgets('shows loading before an empty document list', (tester) async {
    final completer = Completer<http.Response>();
    final client = MockClient((request) => completer.future);
    await pumpViewer(tester, client);
    await tester.pump();
    expect(find.text('Loading documents…'), findsOneWidget);

    completer.complete(reply({'items': []}));
    await tester.pumpAndSettle();
    expect(find.text('No tailored documents yet'), findsOneWidget);
  });

  testWidgets('unsupported servers do not request documents', (tester) async {
    var requests = 0;
    final client = MockClient((request) async {
      requests += 1;
      return reply({'items': []});
    });
    await pumpViewer(tester, client, enabled: false);
    await tester.pumpAndSettle();

    expect(find.text('Documents unavailable'), findsOneWidget);
    expect(requests, 0);
  });

  testWidgets('errors retry safely on a narrow screen and preserve the list', (
    tester,
  ) async {
    var failDocuments = true;
    var failDetail = true;
    var detailRequests = 0;
    final client = MockClient((request) async {
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          if (failDocuments) return reply({'error': 'unavailable'}, 500);
          return reply({
            'items': [documentSummary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          detailRequests += 1;
          if (failDetail) return reply({'error': 'unavailable'}, 500);
          return reply({
            ...documentSummary(),
            'units': [unit('Current summary')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
          return reply({'items': []});
        default:
          return reply({'error': 'not found'}, 404);
      }
    });
    await pumpViewer(tester, client, size: const Size(320, 700));
    await tester.pumpAndSettle();
    expect(
      find.text('Could not load documents. Check your connection and retry.'),
      findsOneWidget,
    );

    failDocuments = false;
    await tester.tap(find.text('Retry'));
    await tester.pumpAndSettle();
    expect(find.text('Resume'), findsOneWidget);

    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    expect(
      find.text(
        'Could not load this document. The other documents are still available.',
      ),
      findsOneWidget,
    );
    expect(find.text('Resume'), findsOneWidget);

    failDetail = false;
    await tester.tap(find.text('Retry'));
    await tester.pumpAndSettle();
    expect(find.text('Current summary'), findsOneWidget);

    await tester.tap(find.text('Resume'));
    await tester.pump();
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    expect(find.text('Current summary'), findsOneWidget);
    expect(detailRequests, 2);
  });

  testWidgets('resets futures and expanded tiles when scope changes', (
    tester,
  ) async {
    final client = MockClient((request) async {
      final profile = request.url.queryParameters['profileId'];
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          expect(profile, 'p1');
          return reply({
            'items': [documentSummary('doc-1')],
          });
        case '/api/mobile/v1/applications/app-2/documents':
          expect(profile, 'p2');
          return reply({
            'items': [documentSummary('doc-2')],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          return reply({
            ...documentSummary('doc-1'),
            'units': [unit('First app')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-2/documents/RESUME':
          return reply({
            ...documentSummary('doc-2'),
            'units': [unit('Second app')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
        case '/api/mobile/v1/applications/app-2/documents/RESUME/versions':
          return reply({'items': []});
        default:
          return reply({'error': 'not found'}, 404);
      }
    });
    final api = LiveApi(server, client: client);
    addTearDown(api.close);
    final device = Device(Uri.parse(server), 'device-token');

    await tester.pumpWidget(viewerApp(api, device: device, enabled: false));
    await tester.pumpAndSettle();
    expect(find.text('Documents unavailable'), findsOneWidget);

    await tester.pumpWidget(viewerApp(api, device: device, enabled: true));
    await tester.pumpAndSettle();
    expect(find.text('Resume'), findsOneWidget);
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    expect(find.text('First app'), findsOneWidget);

    await tester.pumpWidget(
      viewerApp(api, device: device, profile: 'p2', applicationId: 'app-2'),
    );
    await tester.pumpAndSettle();
    expect(find.text('First app'), findsNothing);
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    expect(find.text('Second app'), findsOneWidget);
    expect(find.text('First app'), findsNothing);
  });

  testWidgets('capability off, including read-only devices, prevents starts', (
    tester,
  ) async {
    var requests = 0;
    var regenerationRequests = 0;
    final client = MockClient((request) async {
      requests += 1;
      if (request.url.path.contains('/regenerations')) {
        regenerationRequests += 1;
      }
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          return reply({
            'items': [documentSummary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          return reply({
            ...documentSummary(),
            'units': [unit('Current summary')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
          return reply({'items': []});
        default:
          return reply({'error': 'not found'}, 404);
      }
    });
    await pumpViewer(tester, client, regenerationEnabled: false);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();

    expect(find.text('Current summary'), findsOneWidget);
    expect(find.text('Regenerate'), findsNothing);
    final beforeTap = requests;
    await tester.tap(find.text('Current summary'));
    await tester.pump();
    expect(requests, beforeTap);
    expect(regenerationRequests, 0);
  });

  testWidgets('explicit start is deduplicated and its timer is disposed', (
    tester,
  ) async {
    var starts = 0;
    var statuses = 0;
    String? idempotencyKey;
    final client = MockClient((request) async {
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          return reply({
            'items': [documentSummary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          return reply({
            ...documentSummary(),
            'units': [unit('Current summary')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
          return reply({'items': []});
        case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations':
          starts += 1;
          idempotencyKey = request.headers['Idempotency-Key'];
          expect(request.method, 'POST');
          expect(jsonDecode(request.body), {
            'unitId': 'summary',
            'expectedDocumentRevision': '2026-12-19T12:34:56.123Z',
          });
          return reply(regenerationRow('QUEUED'), 202);
        default:
          if (request.url.path.contains('/regenerations/')) {
            statuses += 1;
            return reply(regenerationRow('DONE'));
          }
          return reply({'error': 'not found'}, 404);
      }
    });
    await pumpViewer(tester, client, regenerationEnabled: true);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();

    expect(find.text('Regenerate'), findsOneWidget);
    await tester.tap(find.text('Regenerate'));
    await tester.pump();
    await pumpUntilFound(tester, find.text('Regeneration queued.'));
    expect(starts, 1);
    await tester.tap(find.text('Regenerate'));
    await tester.pump(const Duration(milliseconds: 100));
    expect(starts, 1);
    expect(idempotencyKey, isNotNull);
    expect(idempotencyKey!.length, greaterThanOrEqualTo(16));

    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump(const Duration(seconds: 2));
    expect(statuses, 0);
    expect(starts, 1);
    expect(tester.takeException(), isNull);
  });

  testWidgets('terminal success reloads every affected document cache', (
    tester,
  ) async {
    const oldRevision = '2026-12-19T12:34:56.123Z';
    const newRevision = '2026-12-19T12:36:56.123Z';
    var regenerated = false;
    var documentListCalls = 0;
    var detailCalls = 0;
    var versionListCalls = 0;
    var versionDetailCalls = 0;
    var starts = 0;
    var statuses = 0;

    Map<String, dynamic> summary() => {
      ...documentSummary(),
      'revision': regenerated ? newRevision : oldRevision,
      'updatedAt': regenerated ? newRevision : oldRevision,
      'versionCount': regenerated ? 2 : 1,
    };

    final client = MockClient((request) async {
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          documentListCalls += 1;
          return reply({
            'items': [summary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          detailCalls += 1;
          return reply({
            ...summary(),
            'units': [
              unit(regenerated ? 'Regenerated summary' : 'Current summary'),
            ],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
          versionListCalls += 1;
          return reply({
            'items': regenerated
                ? [
                    {
                      ...versionSummary('v2', 'REGENERATED'),
                      'detail': 'Summary',
                    },
                    versionSummary('v1'),
                  ]
                : [versionSummary('v1')],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions/v1':
          versionDetailCalls += 1;
          return reply({
            ...versionSummary('v1'),
            'documentId': 'doc-1',
            'kind': 'RESUME',
            'units': [unit('Old summary')],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations':
          starts += 1;
          expect(
            jsonDecode(request.body)['expectedDocumentRevision'],
            oldRevision,
          );
          return reply(regenerationRow('QUEUED'), 202);
        case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job-1':
          statuses += 1;
          if (statuses == 1) return reply(regenerationRow('RUNNING'));
          regenerated = true;
          return reply({
            ...regenerationRow('DONE'),
            'documentRevision': newRevision,
            'currentLatestVersion': {'id': 'v2', 'createdAt': newRevision},
          });
        default:
          return reply({'error': 'not found'}, 404);
      }
    });
    await pumpViewer(tester, client, regenerationEnabled: true);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Written'));
    await tester.pumpAndSettle();
    expect(find.text('Old summary'), findsOneWidget);

    await tester.ensureVisible(find.text('Regenerate'));
    await tester.tap(find.text('Regenerate'));
    await tester.pump();
    await pumpUntilFound(tester, find.text('Regeneration queued.'));
    expect(starts, 1);

    await tester.pump(const Duration(milliseconds: 500));
    await pumpUntilFound(tester, find.text('Regeneration running.'));
    expect(statuses, 1);

    await tester.pump(const Duration(seconds: 1));
    await pumpUntilFound(tester, find.text('Regeneration succeeded.'));
    await tester.pumpAndSettle();
    expect(find.text('Regenerated summary'), findsOneWidget);
    expect(find.text('Current summary'), findsNothing);
    expect(find.text('Old summary'), findsOneWidget);
    expect(find.text('2 versions · 0 left out'), findsOneWidget);
    expect(find.textContaining(newRevision), findsOneWidget);
    expect(documentListCalls, 2);
    expect(detailCalls, 2);
    expect(versionListCalls, 2);
    expect(versionDetailCalls, 2);
    expect(starts, 1);
    expect(statuses, 2);

    await tester.pump(const Duration(seconds: 5));
    expect(starts, 1);
    expect(statuses, 2);
    expect(tester.takeException(), isNull);
  });

  testWidgets('compatible replay follows one job without another poll timer', (
    tester,
  ) async {
    final startReply = Completer<http.Response>();
    var starts = 0;
    var statuses = 0;
    final client = MockClient((request) async {
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          return reply({
            'items': [documentSummary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          return reply({
            ...documentSummary(),
            'units': [unit('Current summary')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
          return reply({'items': []});
        case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations':
          starts += 1;
          return startReply.future;
        default:
          if (request.url.path.contains('/regenerations/')) {
            statuses += 1;
            return reply(regenerationRow('DONE'));
          }
          return reply({'error': 'not found'}, 404);
      }
    });
    await pumpViewer(tester, client, regenerationEnabled: true);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Regenerate'));
    await tester.pump();
    await tester.tap(find.text('Regenerate'));
    await pumpUntilCondition(tester, () => starts == 1);
    startReply.complete(
      http.Response.bytes(
        utf8.encode(jsonEncode(regenerationRow('DONE'))),
        200,
        headers: {'Idempotency-Replayed': 'true'},
      ),
    );
    await pumpUntilFound(tester, find.text('Regeneration succeeded.'));
    await tester.pumpAndSettle();
    expect(starts, 1);
    expect(statuses, 0);
    await tester.pump(const Duration(seconds: 5));
    expect(starts, 1);
    expect(statuses, 0);
    expect(tester.takeException(), isNull);
  });

  testWidgets('failure and outcomeUnknown preserve content and never restart', (
    tester,
  ) async {
    for (final outcomeUnknown in [false, true]) {
      FlutterSecureStorage.setMockInitialValues({});
      var starts = 0;
      var statuses = 0;
      var documentListCalls = 0;
      var detailCalls = 0;
      var versionListCalls = 0;
      final client = MockClient((request) async {
        switch (request.url.path) {
          case '/api/mobile/v1/applications/app-1/documents':
            documentListCalls += 1;
            return reply({
              'items': [documentSummary()],
            });
          case '/api/mobile/v1/applications/app-1/documents/RESUME':
            detailCalls += 1;
            return reply({
              ...documentSummary(),
              'units': [unit('Current summary')],
              'trimmed': null,
            });
          case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
            versionListCalls += 1;
            return reply({'items': []});
          case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations':
            starts += 1;
            return reply(regenerationRow('QUEUED'), 202);
          case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job-1':
            statuses += 1;
            return reply({
              ...regenerationRow('FAILED', outcomeUnknown: outcomeUnknown),
              'error': 'provider detail that must not be shown',
            });
          default:
            return reply({'error': 'not found'}, 404);
        }
      });
      await pumpViewer(
        tester,
        client,
        regenerationEnabled: true,
        size: const Size(320, 700),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Resume'));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('Regenerate'));
      await tester.tap(find.text('Regenerate'));
      await tester.pump();
      await pumpUntilFound(tester, find.text('Regeneration queued.'));
      await tester.pump(const Duration(milliseconds: 500));

      final expected = outcomeUnknown
          ? 'Regeneration outcome is ambiguous. Check the saved document before making another change.'
          : 'Regeneration failed. Showing the last confirmed document.';
      await pumpUntilFound(tester, find.text(expected));
      expect(find.text('Current summary'), findsOneWidget);
      expect(find.text('Regeneration succeeded.'), findsNothing);
      expect(find.textContaining('provider detail'), findsNothing);
      expect(starts, 1);
      expect(statuses, 1);
      expect(documentListCalls, 1);
      expect(detailCalls, 1);
      expect(versionListCalls, 1);
      final button = tester.widget<TextButton>(
        find.ancestor(
          of: find.text('Regenerate'),
          matching: find.byType(TextButton),
        ),
      );
      expect(button.onPressed, isNull);

      await tester.pump(const Duration(seconds: 5));
      expect(starts, 1);
      expect(statuses, 1);
      expect(tester.takeException(), isNull);
    }
  });

  testWidgets('ambiguous start transport never issues another provider start', (
    tester,
  ) async {
    var starts = 0;
    var statuses = 0;
    final client = MockClient((request) async {
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          return reply({
            'items': [documentSummary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          return reply({
            ...documentSummary(),
            'units': [unit('Current summary')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
          return reply({'items': []});
        case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations':
          starts += 1;
          throw http.ClientException('offline');
        default:
          if (request.url.path.contains('/regenerations/')) statuses += 1;
          return reply({'error': 'not found'}, 404);
      }
    });
    await pumpViewer(tester, client, regenerationEnabled: true);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Regenerate'));
    await tester.pump();
    await pumpUntilFound(
      tester,
      find.text(
        'Regeneration start is ambiguous. Check the saved document before trying again.',
      ),
    );
    expect(find.text('Current summary'), findsOneWidget);
    expect(find.text('Regeneration succeeded.'), findsNothing);
    final button = tester.widget<TextButton>(
      find.ancestor(
        of: find.text('Regenerate'),
        matching: find.byType(TextButton),
      ),
    );
    expect(button.onPressed, isNull);
    await tester.pump(const Duration(seconds: 30));
    expect(starts, 1);
    expect(statuses, 0);
    expect(tester.takeException(), isNull);
  });

  testWidgets('only eligible persisted units expose regeneration', (
    tester,
  ) async {
    var regenerationRequests = 0;
    final client = MockClient((request) async {
      if (request.url.path.contains('/regenerations')) {
        regenerationRequests += 1;
      }
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          return reply({
            'items': [
              documentSummary('doc-resume', 'RESUME'),
              documentSummary('doc-cover', 'COVER_LETTER'),
              documentSummary('doc-email', 'EMAIL'),
            ],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          return reply({
            ...documentSummary('doc-resume', 'RESUME'),
            'units': [
              unit('Current summary', 'summary'),
              unit('Own publication', 'publication:1'),
            ],
            'trimmed': [
              {
                'kind': 'unit',
                'unit': unit('Removed summary', 'removed'),
                'index': 0,
              },
            ],
          });
        case '/api/mobile/v1/applications/app-1/documents/COVER_LETTER':
          return reply({
            ...documentSummary('doc-cover', 'COVER_LETTER'),
            'units': [
              unit('Sender details', 'sender'),
              unit('Letter paragraph', 'paragraph:1'),
            ],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/EMAIL':
          return reply({
            ...documentSummary('doc-email', 'EMAIL'),
            'units': [unit('Email body', 'body')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
        case '/api/mobile/v1/applications/app-1/documents/COVER_LETTER/versions':
        case '/api/mobile/v1/applications/app-1/documents/EMAIL/versions':
          return reply({'items': []});
        default:
          return reply({'error': 'not found'}, 404);
      }
    });
    await pumpViewer(tester, client, regenerationEnabled: true);
    await tester.pumpAndSettle();

    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    expect(find.text('Current summary'), findsOneWidget);
    expect(find.text('Own publication'), findsOneWidget);
    expect(find.text('Regenerate'), findsOneWidget);
    await tester.tap(find.text('Left out (1)'));
    await tester.pumpAndSettle();
    expect(find.text('Removed summary'), findsOneWidget);
    expect(find.text('Regenerate'), findsOneWidget);
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Cover letter'));
    await tester.pumpAndSettle();
    expect(find.text('Sender details'), findsOneWidget);
    expect(find.text('Letter paragraph'), findsOneWidget);
    expect(find.text('Regenerate'), findsOneWidget);
    await tester.tap(find.text('Cover letter'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Email'));
    await tester.pumpAndSettle();
    expect(find.text('Email body'), findsOneWidget);
    expect(find.text('Regenerate'), findsNothing);
    expect(regenerationRequests, 0);
    expect(tester.takeException(), isNull);
  });

  testWidgets('late poll completion cannot invalidate a new application scope', (
    tester,
  ) async {
    final statusReply = Completer<http.Response>();
    var app2DocumentCalls = 0;
    var app2DetailCalls = 0;
    var starts = 0;
    var statuses = 0;
    final api = LiveApi(
      server,
      client: MockClient((request) async {
        switch (request.url.path) {
          case '/api/mobile/v1/applications/app-1/documents':
            return reply({
              'items': [documentSummary('doc-1')],
            });
          case '/api/mobile/v1/applications/app-2/documents':
            app2DocumentCalls += 1;
            return reply({
              'items': [documentSummary('doc-2')],
            });
          case '/api/mobile/v1/applications/app-1/documents/RESUME':
            return reply({
              ...documentSummary('doc-1'),
              'units': [unit('First app')],
              'trimmed': null,
            });
          case '/api/mobile/v1/applications/app-2/documents/RESUME':
            app2DetailCalls += 1;
            return reply({
              ...documentSummary('doc-2'),
              'units': [unit('Second app')],
              'trimmed': null,
            });
          case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
          case '/api/mobile/v1/applications/app-2/documents/RESUME/versions':
            return reply({'items': []});
          case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations':
            starts += 1;
            return reply(regenerationRow('QUEUED'), 202);
          case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job-1':
            statuses += 1;
            return statusReply.future;
          default:
            return reply({'error': 'not found'}, 404);
        }
      }),
    );
    addTearDown(api.close);
    final device = Device(Uri.parse(server), 'device-token');

    await tester.pumpWidget(
      viewerApp(api, device: device, regenerationEnabled: true),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Regenerate'));
    await tester.pump();
    await pumpUntilFound(tester, find.text('Regeneration queued.'));
    await tester.pump(const Duration(milliseconds: 500));
    await pumpUntilCondition(tester, () => statuses == 1);

    await tester.pumpWidget(
      viewerApp(
        api,
        device: device,
        profile: 'p2',
        applicationId: 'app-2',
        regenerationEnabled: true,
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    expect(find.text('Second app'), findsOneWidget);

    statusReply.complete(reply(regenerationRow('DONE')));
    await tester.pumpAndSettle();
    expect(find.text('Regeneration succeeded.'), findsNothing);
    expect(find.text('Second app'), findsOneWidget);
    expect(find.text('First app'), findsNothing);
    expect(app2DocumentCalls, 1);
    expect(app2DetailCalls, 1);
    expect(starts, 1);
    expect(statuses, 1);
    expect(tester.takeException(), isNull);
  });

  testWidgets('late start completion is ignored after device and API change', (
    tester,
  ) async {
    final startReply = Completer<http.Response>();
    var documentCalls = 0;
    var detailCalls = 0;
    var starts = 0;
    var statuses = 0;
    final client = MockClient((request) async {
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          documentCalls += 1;
          return reply({
            'items': [documentSummary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          detailCalls += 1;
          return reply({
            ...documentSummary(),
            'units': [unit('Current summary')],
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
    final firstApi = LiveApi(server, client: client);
    final secondApi = LiveApi(server, client: client);
    addTearDown(firstApi.close);
    addTearDown(secondApi.close);
    final firstDevice = Device(Uri.parse(server), 'first-device');
    final secondDevice = Device(Uri.parse(server), 'second-device');

    await tester.pumpWidget(
      viewerApp(firstApi, device: firstDevice, regenerationEnabled: true),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Regenerate'));
    await tester.pump();
    await pumpUntilCondition(tester, () => starts == 1);

    await tester.pumpWidget(
      viewerApp(secondApi, device: secondDevice, regenerationEnabled: true),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Resume'));
    await tester.pumpAndSettle();
    expect(documentCalls, 2);
    expect(detailCalls, 2);

    startReply.complete(reply(regenerationRow('DONE'), 200));
    await tester.pumpAndSettle();
    expect(find.text('Regeneration succeeded.'), findsNothing);
    expect(find.text('Current summary'), findsOneWidget);
    expect(documentCalls, 2);
    expect(detailCalls, 2);
    expect(starts, 1);
    expect(statuses, 0);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'ambiguous start stays quarantined after viewer and process restoration',
    (tester) async {
      FlutterSecureStorage.setMockInitialValues({});
      addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
      final startReply = Completer<http.Response>();
      var starts = 0;
      var statuses = 0;
      var detailCalls = 0;
      final client = MockClient((request) async {
        switch (request.url.path) {
          case '/api/mobile/v1/applications/app-1/documents':
            return reply({
              'items': [documentSummary()],
            });
          case '/api/mobile/v1/applications/app-1/documents/RESUME':
            detailCalls += 1;
            return reply({
              ...documentSummary(),
              'units': [unit('Current summary')],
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
      final secondApi = LiveApi(server, client: client);
      addTearDown(api.close);
      addTearDown(secondApi.close);
      final device = Device(Uri.parse(server), 'device-token');
      await device.save();

      Future<void> openViewer(
        LiveApi openApi,
        Device openDevice, {
        RegenerationAttemptStore? store,
      }) async {
        await tester.pumpWidget(
          viewerApp(
            openApi,
            device: openDevice,
            regenerationEnabled: true,
            regenerationStore: store,
          ),
        );
        await tester.pumpAndSettle();
        await tester.tap(find.text('Resume'));
        await tester.pumpAndSettle();
      }

      await openViewer(api, device);
      await tester.ensureVisible(find.text('Regenerate'));
      await tester.tap(find.text('Regenerate'));
      await tester.pump();
      await pumpUntilCondition(tester, () => starts == 1);

      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pump(const Duration(milliseconds: 100));
      await openViewer(api, device);
      await tester.ensureVisible(find.text('Regenerate'));
      await tester.tap(find.text('Regenerate'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));

      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pump(const Duration(milliseconds: 100));
      final restoredDevice = (await Device.load())!;
      expect(restoredDevice.deviceId == device.deviceId, isTrue);
      await openViewer(
        secondApi,
        restoredDevice,
        store: RegenerationAttemptStore(queue: RegenerationAttemptStoreQueue()),
      );
      await tester.ensureVisible(find.text('Regenerate'));
      await tester.tap(find.text('Regenerate'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));

      final detailsBeforeLateCompletion = detailCalls;
      startReply.complete(reply(regenerationRow('DONE')));
      await tester.pumpAndSettle();
      expect(starts, 1);
      expect(statuses, 0);
      expect(detailCalls, detailsBeforeLateCompletion);
      expect(find.text('Regeneration succeeded.'), findsNothing);
      expect(find.textContaining('ambiguous'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('pending restoration checks once on tap without automatic polling', (
    tester,
  ) async {
    var starts = 0;
    var statuses = 0;
    var app2DocumentCalls = 0;
    var app2DetailCalls = 0;
    final client = MockClient((request) async {
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          return reply({
            'items': [documentSummary('doc-1')],
          });
        case '/api/mobile/v1/applications/app-2/documents':
          app2DocumentCalls += 1;
          return reply({
            'items': [documentSummary('doc-2')],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          return reply({
            ...documentSummary('doc-1'),
            'units': [unit('Current summary')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-2/documents/RESUME':
          app2DetailCalls += 1;
          return reply({
            ...documentSummary('doc-2'),
            'units': [unit('Second app')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
        case '/api/mobile/v1/applications/app-2/documents/RESUME/versions':
          return reply({'items': []});
        case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations':
          starts += 1;
          return reply(regenerationRow('QUEUED'), 202);
        case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job-1':
          statuses += 1;
          return reply(regenerationRow('DONE'));
        default:
          return reply({'error': 'not found'}, 404);
      }
    });
    final firstApi = LiveApi(server, client: client);
    final secondApi = LiveApi(server, client: client);
    final thirdApi = LiveApi(server, client: client);
    addTearDown(firstApi.close);
    addTearDown(secondApi.close);
    addTearDown(thirdApi.close);
    final device = Device(Uri.parse(server), 'device-token');

    Future<void> openViewer(
      LiveApi api, {
      String profile = 'p1',
      String applicationId = 'app-1',
    }) async {
      await tester.pumpWidget(
        viewerApp(
          api,
          device: device,
          profile: profile,
          applicationId: applicationId,
          regenerationEnabled: true,
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Resume'));
      await tester.pumpAndSettle();
    }

    await openViewer(firstApi);
    await tester.tap(find.text('Regenerate'));
    await tester.pump();
    await pumpUntilFound(tester, find.text('Regeneration queued.'));
    expect(starts, 1);
    expect(statuses, 0);

    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump(const Duration(milliseconds: 100));
    await openViewer(secondApi, profile: 'p2', applicationId: 'app-2');
    expect(find.text('Second app'), findsOneWidget);
    expect(find.text('Check status'), findsNothing);
    expect(find.textContaining('ambiguous'), findsNothing);
    expect(statuses, 0);

    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump(const Duration(milliseconds: 100));
    await openViewer(thirdApi);
    await pumpUntilFound(tester, find.text('Check status'));
    expect(find.text('Regenerate'), findsNothing);
    await tester.pump(const Duration(minutes: 1));
    expect(starts, 1);
    expect(statuses, 0);
    expect(app2DocumentCalls, 1);
    expect(app2DetailCalls, 1);
    final records = await RegenerationAttemptStore(
      queue: regenerationQueue,
    ).readAll();
    final saved = records.where(
      (record) => record.scope.matchesDevice(device, 'p1', 'app-1'),
    );
    expect(saved, hasLength(1));
    expect(saved.single.phase, RegenerationAttemptPhase.pending);
    await tester.ensureVisible(find.text('Check status'));
    await tester.tap(find.text('Check status'));
    await tester.pumpAndSettle();
    expect(find.text('Regeneration succeeded.'), findsOneWidget);
    expect(find.text('Check status'), findsNothing);
    expect(find.text('Regenerate'), findsOneWidget);
    expect(
      await RegenerationAttemptStore(queue: regenerationQueue).readAll(),
      isEmpty,
    );
    expect(starts, 1);
    expect(statuses, 1);
    expect(tester.takeException(), isNull);
  });

  for (final scenario in [
    'running',
    'queued',
    'changed',
    'status disabled',
    'failed',
    'unknown',
    'wrong job',
    'malformed',
    '401',
    '403',
    '404',
    '410',
    '429',
    '503',
    'offline',
    'timeout',
    'disposed',
    'quarantined',
    'replaced',
    'storage',
  ]) {
    testWidgets('read-only saved job: $scenario', (tester) async {
      await tester.binding.setSurfaceSize(const Size(320, 700));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final device = Device(Uri.parse(server), 'device-token');
      final store = RegenerationAttemptStore(queue: regenerationQueue);
      final scope = RegenerationAttemptScope.fromDevice(
        device,
        'p1',
        'app-1',
        RegenerationKind.resume,
        'summary',
      );
      RegenerationAttemptRecord record(
        RegenerationAttemptPhase phase, [
        String key = 'saved-regeneration-0001',
      ]) => RegenerationAttemptRecord(
        scope: scope,
        expectedDocumentRevision: '2026-12-19T12:34:56.123Z',
        idempotencyKey: key,
        jobId: 'job-1',
        phase: phase,
      );
      final pending = record(RegenerationAttemptPhase.pending);
      await store.create(pending);
      final barrier = Completer<void>();
      var checks = 0;
      var writes = 0;
      var details = 0;
      var summaries = 0;
      var histories = 0;
      final api = LiveApi(
        server,
        client: MockClient((request) async {
          if (request.method != 'GET') writes++;
          switch (request.url.path) {
            case '/api/mobile/v1/applications/app-1/documents':
              summaries++;
              return reply({
                'items': [documentSummary()],
              });
            case '/api/mobile/v1/applications/app-1/documents/RESUME':
              details++;
              return reply({
                ...documentSummary(),
                'units': [unit('Summary text')],
                'trimmed': null,
              });
            case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
              histories++;
              return reply({'items': []});
            case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job-1':
              checks++;
              expect(request.url.queryParameters, {
                'profileId': 'p1',
                'unitId': 'summary',
              });
              expect(request.headers.containsKey('Idempotency-Key'), isFalse);
              await barrier.future;
              final status = int.tryParse(scenario);
              if (status != null) return reply({}, status);
              return switch (scenario) {
                'running' ||
                'queued' ||
                'failed' => reply(regenerationRow(scenario.toUpperCase())),
                'unknown' => reply(
                  regenerationRow('FAILED', outcomeUnknown: true),
                ),
                'wrong job' => reply({
                  ...regenerationRow('DONE'),
                  'jobId': 'job-2',
                }),
                'malformed' => reply({
                  ...regenerationRow('DONE'),
                  'extra': true,
                }),
                'changed' => reply({
                  ...regenerationRow('DONE'),
                  'outcome': 'changed',
                }),
                'offline' => throw http.ClientException('offline'),
                'timeout' => throw TimeoutException('timeout'),
                _ => reply(regenerationRow('DONE')),
              };
            default:
              return reply({}, 404);
          }
        }),
      );
      addTearDown(api.close);
      await tester.pumpWidget(
        viewerApp(
          api,
          device: device,
          regenerationStore: store,
          regenerationStatusEnabled: scenario != 'status disabled',
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Resume'));
      await tester.pumpAndSettle();
      expect(find.text('Regenerate'), findsNothing);
      final check = find.text('Check status');
      if (scenario == 'status disabled') {
        expect(check, findsNothing);
        expect(
          find.textContaining('Status checks are disabled'),
          findsOneWidget,
        );
        expect(checks, 0);
        expect(writes, 0);
        expect(
          (await store.readAll()).single.phase,
          RegenerationAttemptPhase.pending,
        );
        return;
      }
      await tester.ensureVisible(check);
      expect(checks, 0);
      await tester.tap(check);
      await tester.tap(check);
      await pumpUntilCondition(tester, () => checks == 1);
      if (scenario == 'disposed') {
        await tester.pumpWidget(const SizedBox.shrink());
      } else if (scenario == 'quarantined') {
        await store.update(record(RegenerationAttemptPhase.ambiguous));
      } else if (scenario == 'replaced') {
        await store.clear(
          pending,
          RegenerationProjection.fromJson(regenerationRow('DONE')),
        );
        await store.create(
          record(RegenerationAttemptPhase.pending, 'saved-regeneration-0002'),
        );
      } else if (scenario == 'storage') {
        FlutterSecureStorage.setMockInitialValues({
          RegenerationAttemptStore.storageKey: 'broken',
        });
      }
      barrier.complete();
      await tester.pumpAndSettle();
      await tester.pump(const Duration(minutes: 1));
      expect(checks, 1);
      expect(writes, 0);
      expect(find.text('Regenerate'), findsNothing);
      expect(tester.takeException(), isNull);
      if (scenario == 'changed') {
        expect(await store.readAll(), isEmpty);
        expect([summaries, details, histories], [2, 2, 2]);
        expect(find.textContaining('without replacing'), findsOneWidget);
      } else if (scenario == 'storage') {
        expect(find.textContaining('Could not verify'), findsOneWidget);
        await expectLater(store.readAll(), throwsFormatException);
      } else {
        final saved = (await store.readAll()).single;
        final expected = switch (scenario) {
          'failed' => RegenerationAttemptPhase.failed,
          'unknown' ||
          'wrong job' ||
          'malformed' ||
          '404' ||
          '410' ||
          'quarantined' => RegenerationAttemptPhase.ambiguous,
          _ => RegenerationAttemptPhase.pending,
        };
        expect(saved.phase, expected);
        expect(
          saved.idempotencyKey,
          scenario == 'replaced'
              ? 'saved-regeneration-0002'
              : pending.idempotencyKey,
        );
        final retryCheck = [
          'running',
          'queued',
          '429',
          '503',
          'timeout',
          'offline',
        ].contains(scenario);
        expect(check, retryCheck ? findsOneWidget : findsNothing);
        expect([summaries, details, histories], [1, 1, 1]);
      }
    });
  }

  testWidgets('plain failure remains quarantined after process restoration', (
    tester,
  ) async {
    var starts = 0;
    var statuses = 0;
    final client = MockClient((request) async {
      switch (request.url.path) {
        case '/api/mobile/v1/applications/app-1/documents':
          return reply({
            'items': [documentSummary()],
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME':
          return reply({
            ...documentSummary(),
            'units': [unit('Current summary')],
            'trimmed': null,
          });
        case '/api/mobile/v1/applications/app-1/documents/RESUME/versions':
          return reply({'items': []});
        case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations':
          starts += 1;
          return reply(regenerationRow('QUEUED'), 202);
        case '/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job-1':
          statuses += 1;
          return reply(regenerationRow('FAILED'));
        default:
          return reply({'error': 'not found'}, 404);
      }
    });
    final firstApi = LiveApi(server, client: client);
    final secondApi = LiveApi(server, client: client);
    addTearDown(firstApi.close);
    addTearDown(secondApi.close);
    final device = Device(Uri.parse(server), 'device-token');

    Future<void> openViewer(LiveApi api) async {
      await tester.pumpWidget(
        viewerApp(api, device: device, regenerationEnabled: true),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Resume'));
      await tester.pumpAndSettle();
    }

    await openViewer(firstApi);
    await tester.tap(find.text('Regenerate'));
    await tester.pump();
    await pumpUntilFound(tester, find.text('Regeneration queued.'));
    await tester.pump(const Duration(milliseconds: 500));
    await pumpUntilFound(
      tester,
      find.text('Regeneration failed. Showing the last confirmed document.'),
    );

    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump(const Duration(milliseconds: 100));
    await openViewer(secondApi);
    await pumpUntilFound(
      tester,
      find.text(
        'Regeneration failed. Check the saved document or web app before making another change.',
      ),
    );
    final button = tester.widget<TextButton>(
      find.ancestor(
        of: find.text('Regenerate'),
        matching: find.byType(TextButton),
      ),
    );
    expect(button.onPressed, isNull);
    await tester.tap(find.text('Regenerate'));
    await tester.pump(const Duration(milliseconds: 100));
    expect(starts, 1);
    expect(statuses, 1);
    final records = await RegenerationAttemptStore(
      queue: regenerationQueue,
    ).readAll();
    expect(records.single.phase, RegenerationAttemptPhase.failed);
    expect(tester.takeException(), isNull);
  });
}
