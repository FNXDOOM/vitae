import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/io_client.dart';
import 'package:integration_test/integration_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:vitae_mobile/data/demo_data.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/data/regeneration_attempt_store.dart';
import 'package:vitae_mobile/data/reply_receipt_store.dart';
import 'package:vitae_mobile/data/search_receipt_store.dart';
import 'package:vitae_mobile/design/tokens.dart';
import 'package:vitae_mobile/design/widgets.dart';
import 'package:vitae_mobile/features/pdf_proof.dart';
import 'package:vitae_mobile/main.dart' show DossierApp;

// Faults are injected on the client side only. Lose a real successful
// acknowledgement, then require an identical retry over HTTPS.
class _Transport extends http.BaseClient {
  _Transport(this.inner);
  final http.Client inner;
  bool offline = false;
  bool loseNextCreate = false;
  bool loseNextEdit = false;
  bool loseNextDecision = false;
  bool loseNextMail = false;
  bool loseNextDocumentStart = false;
  String? lostStartKey;
  String? lookupKey;
  final attempts = <(String?, String)>[];

  @override
  Future<http.StreamedResponse> send(http.BaseRequest request) async {
    if (offline) throw http.ClientException('Offline');
    final create =
        request.method == 'POST' && request.url.path.endsWith('/applications');
    final change =
        request.method == 'POST' &&
        (request.url.path.endsWith('/changes') ||
            request.url.path.endsWith('/document-chat') ||
            request.url.path.endsWith('/document-restore'));
    final decision =
        request.method == 'POST' && request.url.path.contains('/agent-drafts/');
    final mail =
        request.method == 'POST' &&
        request.url.path.endsWith('/inbox/messages');
    if (create || change || decision || mail) {
      attempts.add((
        request.headers['Idempotency-Key'],
        (request as http.Request).body,
      ));
    }
    final response = await inner.send(request);
    if (request.url.path.endsWith('/ai')) {
      if (request.method == 'POST' &&
          loseNextDocumentStart &&
          response.statusCode == 202) {
        loseNextDocumentStart = false;
        lostStartKey = request.headers['Idempotency-Key'];
        await response.stream.drain<void>();
        throw http.ClientException('Lost document start');
      }
      if (request.method == 'GET') {
        lookupKey = request.headers['Idempotency-Key'];
      }
    }
    if (mail && loseNextMail && response.statusCode == 204) {
      loseNextMail = false;
      await response.stream.drain<void>();
      throw http.ClientException('Lost mail acknowledgement');
    }
    if (decision && loseNextDecision && response.statusCode == 204) {
      loseNextDecision = false;
      await response.stream.drain<void>();
      throw http.ClientException('Lost decision acknowledgement');
    }
    if (change &&
        loseNextEdit &&
        (response.statusCode == 200 || response.statusCode == 204)) {
      loseNextEdit = false;
      await response.stream.drain<void>();
      throw http.ClientException('Lost document acknowledgement');
    }
    if (create && loseNextCreate && response.statusCode == 201) {
      loseNextCreate = false;
      await response.stream.drain<void>();
      throw http.ClientException('Lost acknowledgement');
    }
    return response;
  }

  @override
  void close() => inner.close();
}

// Started by TestFlutterJourneysHTTPS. Never touch the user's paired account,
// system trust store or appearance preferences.
void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  final file = File(const String.fromEnvironment('VITAE_FIXTURE'));
  final config = jsonDecode(file.readAsStringSync()) as Json;
  final origin = serverOrigin(config['origin']);
  if (origin.host != '127.0.0.1') throw StateError('Expected loopback');
  final tls = SecurityContext()
    ..setTrustedCertificatesBytes(utf8.encode(config['certificate']));
  late _Transport transport;
  LiveApi connect(String server) {
    if (serverOrigin(server) != origin) throw StateError('Unexpected server');
    transport = _Transport(
      IOClient(HttpClient(context: tls)..findProxy = (_) => 'DIRECT'),
    );
    return LiveApi(server, client: transport);
  }

  final device = Device(origin, config['token']);
  final profile = config['profile'] as String;
  final application = config['application'] as String;
  late LiveApi api;
  setUp(() async {
    SharedPreferences.setMockInitialValues({});
    FlutterSecureStorage.setMockInitialValues({});
    await device.save();
    await device.rememberProfile(profile);
    api = connect(origin.origin);
  });
  tearDown(() => api.close());

  Future<void> settle(WidgetTester t) async {
    await t.pumpAndSettle(
      const Duration(milliseconds: 100),
      EnginePhase.sendSemanticsUpdate,
      const Duration(seconds: 20),
    );
  }

  Future<void> wait(WidgetTester t, Finder finder) async {
    for (var i = 0; i < 120 && finder.evaluate().isEmpty; i++) {
      await t.pump(const Duration(milliseconds: 100));
    }
    expect(finder, findsWidgets);
    await settle(t);
  }

  Future<void> tap(WidgetTester t, Finder finder) async {
    await wait(t, finder);
    await t.ensureVisible(finder.last);
    await settle(t);
    await t.tap(finder.last);
    await settle(t);
  }

  Future<AppearanceController> launch(WidgetTester t) async {
    await t.pumpWidget(const SizedBox.shrink());
    final controller = AppearanceController();
    await controller.load();
    await t.pumpWidget(
      DossierApp(
        controller: controller,
        repository: DemoRepository(),
        resumeLive: await Device.load() != null,
        apiFactory: connect,
      ),
    );
    await wait(
      t,
      config['journey'] != null
          ? find.text('Forma Studio')
          : find.byTooltip('Profile sections'),
    );
    expect(find.textContaining('Northstar Health'), findsNothing);
    return controller;
  }

  if (config['journey'] == 'standalone-find') {
    testWidgets(
      'Standalone: check saved search and score without scheduling work',
      (t) async {
        final receipts = SearchReceiptStore(device, profile);
        final key = config['search'] as String;
        await receipts.save(key, previous: null);
        await launch(t);
        await tap(t, find.text('Find'));
        await wait(t, find.text('Book editor'));
        expect(find.text('Search portals'), findsNothing);
        expect(find.text('Score position'), findsNothing);
        await tap(t, find.text('Check last search'));
        await wait(t, find.text('Search complete. 7 new positions.'));
        await tap(t, find.text('Check score status'));
        await wait(t, find.text('82% match'));
        expect(await receipts.read(), key);
        await tap(t, find.text('Start application'));
        expect(find.text('Review in browser'), findsNothing);
        await tap(t, find.text('Cancel'));
      },
    );
    return;
  }

  if (config['journey'] == 'standalone-message') {
    testWidgets('Standalone: draft a follow-up without sending', (t) async {
      await launch(t);
      await tap(t, find.text('Inbox'));
      await wait(t, find.text('Portfolio review'));
      await tap(t, find.text('Forma Studio'));
      await tap(t, find.text('Saved message'));
      await tap(t, find.text('Draft a follow-up'));
      await tap(t, find.text('Create draft'));
      await tap(t, find.text('Check draft status'));
      if (find.text('Check draft status').evaluate().isNotEmpty) {
        await tap(t, find.text('Check draft status'));
      }
      await wait(t, find.text('Any news?'));
      await tap(t, find.text('Close message'));
    });
    return;
  }
  if (config['journey'] == 'standalone-mail') {
    testWidgets('Standalone: check old receipts without sending', (t) async {
      final replies = ReplyReceiptStore(device, profile, application);
      final deliveries = ReplyReceiptStore(
        device,
        profile,
        application,
        delivery: true,
      );
      await replies.reserve('native-mail', 'a' * 64);
      await deliveries.reserve('follow-up', 'b' * 64);
      await launch(t);
      await tap(t, find.text('Inbox'));
      await wait(t, find.text('Portfolio review'));
      await tap(t, find.text('Forma Studio'));
      await tap(t, find.text('Check reply status'));
      await wait(t, find.textContaining('Delivery unconfirmed'));
      expect(await replies.read(), {'native-mail': 'a' * 64});
      expect(find.text('Review saved follow-up'), findsNothing);
      await tap(t, find.text('Check follow-up delivery'));
      await wait(t, find.text('Gmail accepted the message.'));
      expect(await deliveries.read(), isEmpty);
      expect(await replies.read(), {'native-mail': 'a' * 64});
    });
    testWidgets('Standalone: clear a local interview and keep the round', (
      t,
    ) async {
      await launch(t);
      await tap(t, find.text('Inbox'));
      await wait(t, find.text('Portfolio review'));
      await tap(t, find.text('Forma Studio'));
      await tap(t, find.text('Clear interview date'));
      await tap(t, find.text('Clear date'));
      await wait(t, find.text('Interview date cleared.'));
      await tap(t, find.text('Done'));
      await wait(t, find.text('Set interview date'));
      await tap(t, find.text('Notes, interviews and history'));
      await tap(t, find.text('Prepare for interview'));
      await tap(t, find.text('Create checklist'));
      await tap(t, find.text('Check checklist status'));
      if (find.text('Check checklist status').evaluate().isNotEmpty) {
        await tap(t, find.text('Check checklist status'));
      }
      await wait(t, find.text('Review the job'));
      await tap(t, find.text('Check requirements'));
      await tap(t, find.text('Run check'));
      await tap(t, find.text('Check requirements status'));
      if (find.text('Check requirements status').evaluate().isNotEmpty) {
        await tap(t, find.text('Check requirements status'));
      }
      await wait(t, find.text('1 of 2 requirements covered'));
    });
    testWidgets('Standalone: record a follow-up sent elsewhere', (t) async {
      await launch(t);
      await tap(t, find.text('Inbox'));
      await wait(t, find.text('Portfolio review'));
      await tap(t, find.text('Forma Studio'));
      await tap(t, find.text('Saved message'));
      await wait(t, find.text('Hello'));
      await tap(t, find.text('I sent it'));
      await tap(t, find.text('Record as sent'));
      await wait(t, find.text('Contact recorded.'));
      await tap(t, find.text('Saved message'));
      await wait(t, find.text('No saved follow-up or offer reply.'));
    });
    testWidgets('Standalone: edit an unsent reply and reopen it', (t) async {
      await launch(t);
      await tap(t, find.text('Inbox'));
      await wait(t, find.text('Portfolio review'));
      await tap(t, find.text('Forma Studio'));
      expect(find.text('Review replies on the web'), findsNothing);
      expect(find.text('Review email on the web'), findsNothing);
      await tap(t, find.text('Draft latest reply'));
      await t.enterText(
        find.widgetWithText(TextFormField, 'Your reply'),
        'Tuesday works.',
      );
      await t.pump();
      await tap(t, find.text('Save draft'));
      await wait(t, find.textContaining('Reply saved in Vitae'));
      await tap(t, find.text('Draft latest reply'));
      await wait(t, find.text('Tuesday works.'));
      expect(find.text('Review and send'), findsNothing);
    });
    testWidgets(
      'Standalone: confirm saved mail handling and retry a lost acknowledgement',
      (t) async {
        await launch(t);
        await tap(t, find.text('Inbox'));
        await wait(t, find.text('Portfolio review'));
        await tap(t, find.text('Manage saved mail'));
        await tap(t, find.text('Portfolio review'));
        await wait(t, find.text('Saved locally'));
        await tap(t, find.text('No reply needed'));
        await tap(t, find.text('Cancel'));
        expect(transport.attempts, isEmpty);
        await tap(t, find.text('No reply needed'));
        transport.loseNextMail = true;
        await tap(t, find.text('Confirm'));
        await tap(t, find.text('Retry update'));
        expect(transport.attempts, hasLength(2));
        expect(transport.attempts.first, transport.attempts.last);
        await tap(t, find.text('Portfolio review'));
        await wait(t, find.text('Reopen'));
        expect(await api.inbox(device, profile), isEmpty);
      },
    );
    return;
  }
  if (config['journey'] == 'standalone-agent') {
    testWidgets('Standalone: review, cancel dismissal and explicitly approve', (
      t,
    ) async {
      await launch(t);
      await tap(t, find.text('Agent drafts'));
      await wait(t, find.text('Read documents'));
      expect(find.text('Review on the web'), findsNothing);
      expect(find.text('Candidates'), findsNothing);
      await tap(t, find.text('Read documents'));
      await wait(t, find.text('Private review text'));
      await tap(t, find.byType(CloseButton));
      await tap(t, find.text('Dismiss'));
      await tap(t, find.text('Cancel'));
      await tap(t, find.text('Approve'));
      expect(
        (await api.agentDrafts(
          device,
          profile,
          null,
        )).items.single.applicationId,
        application,
      );
      transport.loseNextDecision = true;
      await tap(t, find.text('Add to Track'));
      await wait(t, find.text('Retry approval'));
      expect((await api.agentDrafts(device, profile, null)).items, isEmpty);
      await tap(t, find.text('Retry approval'));
      expect(transport.attempts, hasLength(2));
      expect(transport.attempts.first.$1, isNotEmpty);
      expect(transport.attempts.first, transport.attempts.last);
      await wait(t, find.text('No drafts awaiting review'));
      expect((await api.agentDrafts(device, profile, null)).items, isEmpty);
    });
    return;
  }

  if (config['journey'] == 'standalone-documents') {
    testWidgets(
      'Standalone: check jobs, retry a lost edit, undo a rewrite and restore',
      (t) async {
        final attempts = RegenerationAttemptStore();
        final whole = attempts.forDocuments();
        await whole.create(
          RegenerationAttemptRecord(
            scope: RegenerationAttemptScope.fromDevice(
              device,
              profile,
              application,
              RegenerationKind.resume,
              'generate',
            ),
            expectedDocumentRevision: config['revision'] as String,
            idempotencyKey: draftKey(),
            jobId: config['documentJob'] as String,
            phase: RegenerationAttemptPhase.pending,
          ),
        );
        await attempts.create(
          RegenerationAttemptRecord(
            scope: RegenerationAttemptScope.fromDevice(
              device,
              profile,
              application,
              RegenerationKind.resume,
              'summary',
            ),
            expectedDocumentRevision: config['revision'] as String,
            idempotencyKey: draftKey(),
            jobId: config['job'] as String,
            phase: RegenerationAttemptPhase.pending,
          ),
        );
        await launch(t);
        await tap(t, find.text('Docs'));
        await tap(t, find.text('Forma Studio'));
        await tap(t, find.text('Check status'));
        expect(await whole.readAll(), isEmpty);
        expect(await attempts.readAll(), hasLength(1));
        expect(find.text('Generate Resume'), findsNothing);
        await tap(t, find.text('Resume'));
        await wait(t, find.text('Current summary'));
        expect(find.text('Regenerate'), findsNothing);
        await tap(t, find.text('Check status'));
        await wait(
          t,
          find.text(
            'Regeneration completed without replacing the changed part.',
          ),
        );
        expect(await attempts.readAll(), isEmpty);
        expect(transport.attempts, isEmpty);
        final card = find
            .ancestor(
              of: find.text('Current summary'),
              matching: find.byType(PaperCard),
            )
            .first;
        await tap(t, find.descendant(of: card, matching: find.text('Edit')));
        const replacement = 'Edited through standalone Go.';
        await t.enterText(find.byType(TextFormField).last, replacement);
        await t.pump();
        transport.loseNextEdit = true;
        await tap(t, find.text('Save'));
        await tap(t, find.text('Retry save'));
        await wait(t, find.text(replacement));
        expect(transport.attempts, hasLength(2));
        expect(transport.attempts.first.$1, isNotEmpty);
        expect(transport.attempts.first, transport.attempts.last);
        await wait(t, find.text('Rewritten role'));
        await tap(t, find.text('Undo rewrite'));
        await tap(t, find.text('Confirm change'));
        await wait(t, find.text('Led Go projects'));
        expect(find.text(replacement), findsOneWidget);
        expect(find.text('Undo rewrite'), findsNothing);
        await tap(t, find.text('Written'));
        await tap(t, find.text('Restore version'));
        expect(transport.attempts, hasLength(3));
        await tap(t, find.text('Confirm restore'));
        await wait(t, find.text('Old summary'));
        expect(transport.attempts, hasLength(4));
        final restored = await api.document(
          device,
          profile,
          application,
          DocumentKind.resume,
        );
        expect(restored.units!.single.text, 'Old summary');
        await tap(t, find.text('Document history'));
        await tap(t, find.text('Undo latest change'));
        transport.loseNextEdit = true;
        await tap(t, find.text('Confirm restore'));
        await tap(t, find.text('Retry restore'));
        await wait(t, find.text('Resume'));
        expect(transport.attempts, hasLength(6));
        expect(transport.attempts[4], transport.attempts[5]);
        await tap(t, find.text('Resume'));
        await wait(t, find.text(replacement));
        await tap(t, find.text('Document conversation'));
        await tap(t, find.text('Undo reply'));
        transport.loseNextEdit = true;
        await tap(t, find.text('Confirm undo'));
        await tap(t, find.text('Retry undo'));
        await wait(t, find.text('Resume'));
        expect(transport.attempts, hasLength(8));
        expect(transport.attempts[6], transport.attempts[7]);
        await tap(t, find.text('Document conversation'));
        await wait(t, find.text('Changes undone'));
        expect(find.text('Undo reply'), findsNothing);
        await t.pageBack();
        await settle(t);
        await tap(t, find.text('Resume'));
        await wait(t, find.text(replacement));
        final summaryCard = find
            .ancestor(
              of: find.text(replacement),
              matching: find.byType(PaperCard),
            )
            .first;
        await tap(
          t,
          find.descendant(
            of: summaryCard,
            matching: find.text('Refine this part'),
          ),
        );
        await t.enterText(find.byType(TextField).last, 'Shorten this summary');
        transport.loseNextDocumentStart = true;
        await tap(t, find.text('Start'));
        await tap(t, find.text('Find request'));
        expect(transport.lostStartKey, isNotEmpty);
        expect(transport.lookupKey, transport.lostStartKey);
        if (find.text('Check status').evaluate().isNotEmpty) {
          await tap(t, find.text('Check status'));
        }
        await wait(t, find.text('Short summary'));
        expect(await whole.readAll(), isEmpty);
        expect(find.text('Led Go projects'), findsOneWidget);
        await tap(t, find.text('Document conversation'));
        await wait(t, find.text('About: Summary'));
        await wait(t, find.text('Shortened the summary.'));
        await t.pageBack();
        await settle(t);
        await tap(t, find.text('Ask about this job'));
        await t.enterText(find.byType(TextField).last, 'How big is this team?');
        await tap(t, find.text('Ask'));
        await tap(t, find.text('Check status'));
        await wait(t, find.text('Answer saved in Document conversation.'));
        expect(await whole.readAll(), isEmpty);
        await tap(t, find.text('Document conversation'));
        await wait(t, find.text('Ask about team size.'));
        await t.pageBack();
        await settle(t);
        await tap(t, find.byTooltip('Close documents'));
        await tap(t, find.text('Archive Studio'));
        debugPrint('Windows journey: opening saved résumé layout');
        await tap(t, find.text('Edit sent copy'));
        await tap(t, find.text('Saved résumé layout'));
        await tap(t, find.text('Print link addresses'));
        await tap(t, find.text('Update layout'));
        await wait(t, find.text('Print link addresses'));
        expect(
          t
              .widget<SwitchListTile>(
                find.widgetWithText(SwitchListTile, 'Print link addresses'),
              )
              .value,
          isTrue,
        );
        debugPrint('Windows journey: saved layout reloaded');
        await t.pageBack();
        await settle(t);
        debugPrint('Windows journey: editing saved role and linked skills');
        await tap(t, find.text('Edit entry details'));
        await tap(t, find.text('Experience: Role'));
        await t.enterText(
          find.byKey(const ValueKey('draft-role')),
          'Corrected role',
        );
        await tap(t, find.text('Edit linked skills'));
        await tap(t, find.text('Hide all skills'));
        await tap(t, find.text('Use selection'));
        await tap(t, find.text('Review details'));
        await tap(t, find.text('Save details'));
        await wait(t, find.text('Sent copy updated. Nothing was resent.'));
        debugPrint('Windows journey: combined edit saved');
        await tap(t, find.text('Add a résumé entry'));
        await tap(t, find.text('Publications'));
        await t.enterText(
          find.byKey(const ValueKey('draft-citation')),
          'Sent report',
        );
        await tap(t, find.text('Review entry'));
        await tap(t, find.text('Add entry'));
        await tap(t, find.text('Copy to shared profile'));
        await tap(t, find.text('Publications: Publication "Sent report"'));
        await tap(t, find.text('Copy entry'));
        await wait(
          t,
          find.text('Copied to the shared profile. Nothing was resent.'),
        );
        await tap(t, find.text('Sync résumé from profile'));
        await tap(t, find.text('Apply sync'));
        await wait(t, find.text('Sent copy updated. Nothing was resent.'));
        await tap(t, find.text('New section for this copy'));
        debugPrint('Windows journey: creating saved section');
        await t.enterText(
          find.byKey(const ValueKey('custom-title')),
          'Archive panels',
        );
        await tap(t, find.text('Next: first item'));
        await t.enterText(
          find.byKey(const ValueKey('custom-title')),
          'First panel',
        );
        await tap(t, find.text('Review section'));
        await tap(t, find.text('Create section'));
        await tap(t, find.text('Add item to custom section'));
        await tap(t, find.text('Archive panels (Entries)'));
        await t.enterText(
          find.byKey(const ValueKey('custom-title')),
          'Second panel',
        );
        await tap(t, find.text('Review item'));
        await tap(t, find.text('Add item'));
        await wait(t, find.text('Sent copy updated. Nothing was resent.'));
        await t.pageBack();
        await settle(t);
        await tap(t, find.byTooltip('Close documents'));
        await tap(t, find.text('Tile Workshop'));
        await tap(t, find.text('Email'));
        await wait(t, find.text('Original subject'));
        expect(find.text('Refine this part'), findsNWidgets(2));
        await tap(t, find.text('Refine this part').first);
        await t.enterText(
          find.byType(TextField).last,
          'Shorten the application subject',
        );
        transport.loseNextDocumentStart = true;
        await tap(t, find.text('Start'));
        await tap(t, find.text('Find request'));
        expect(transport.lookupKey, transport.lostStartKey);
        if (find.text('Check status').evaluate().isNotEmpty) {
          await tap(t, find.text('Check status'));
        }
        await wait(t, find.text('New subject'));
        expect(find.text('Original body'), findsOneWidget);
        expect(await whole.readAll(), isEmpty);
        await tap(t, find.text('Rewrite email'));
        await wait(t, find.textContaining('No email will be sent'));
        transport.loseNextDocumentStart = true;
        await tap(t, find.text('Start'));
        await tap(t, find.text('Find request'));
        expect(transport.lookupKey, transport.lostStartKey);
        if (find.text('Check status').evaluate().isNotEmpty) {
          await tap(t, find.text('Check status'));
        }
        await wait(t, find.text('Application: Designer'));
        expect(find.text('private@example.invalid'), findsOneWidget);
        expect(await whole.readAll(), isEmpty);
        await tap(t, find.text('Undo email rewrite'));
        await tap(t, find.text('Confirm change'));
        await wait(t, find.text('New subject'));
        expect(find.text('Original body'), findsOneWidget);
        expect(find.text('Undo email rewrite'), findsNothing);
        await tap(t, find.text('Refine drafts together'));
        await t.enterText(
          find.byType(TextField).last,
          'Shorten these drafts together',
        );
        await tap(t, find.text('Start'));
        await tap(t, find.text('Check status'));
        if (find.text('Check status').evaluate().isNotEmpty) {
          await tap(t, find.text('Check status'));
        }
        await tap(t, find.text('Document conversation'));
        await wait(t, find.text('Shortened all three.'));
        expect(await whole.readAll(), isEmpty);
        await t.pageBack();
        await settle(t);
        await tap(t, find.text('Draft sections'));
        await tap(t, find.text('Add from profile'));
        await tap(t, find.text('Certifications'));
        await tap(t, find.text('Add to draft'));
        await wait(t, find.text('Certifications'));
        await tap(t, find.text('New section for this draft'));
        await t.enterText(find.byKey(const ValueKey('custom-title')), 'Talks');
        await tap(t, find.text('Next: first item'));
        await t.enterText(find.byKey(const ValueKey('custom-title')), 'Access');
        await t.enterText(
          find.byKey(const ValueKey('custom-details')),
          'Presented research',
        );
        await tap(t, find.text('Review section'));
        await tap(t, find.text('Create section'));
        await wait(t, find.text('Talks'));
        await tap(t, find.text('Add item to custom section'));
        await tap(t, find.text('Talks (Entries)'));
        await t.enterText(
          find.byKey(const ValueKey('custom-title')),
          'Second talk',
        );
        await tap(t, find.text('Review item'));
        await tap(t, find.text('Add item'));
        await wait(t, find.text('Talks'));
        await tap(t, find.text('Add a résumé entry'));
        await tap(t, find.text('Projects'));
        await t.enterText(
          find.byKey(const ValueKey('draft-name')),
          'Open studio',
        );
        await t.enterText(
          find.byKey(const ValueKey('draft-bullets')),
          '- Built tools',
        );
        await tap(t, find.text('Review entry'));
        await tap(t, find.text('Add entry'));
        await tap(t, find.text('Copy to shared profile'));
        await tap(t, find.text('Projects: Open studio project'));
        await tap(t, find.text('Copy entry'));
        await tap(t, find.text('Copy to shared profile'));
        await tap(t, find.text('Talks: Access · new section'));
        await tap(t, find.text('Copy entry'));
        // A refreshed list can retain a scroll offset below the first actions.
        Future<void> showDraftActions() async {
          await wait(t, find.text('Sync résumé from profile'));
          await t.drag(find.byType(ListView).last, const Offset(0, 600));
          await settle(t);
        }

        await showDraftActions();
        await tap(t, find.text('Edit résumé header'));
        await t.enterText(
          find.byKey(const ValueKey('header-headline')),
          'Studio designer',
        );
        await tap(t, find.text('Review'));
        await tap(t, find.text('Save header'));
        await tap(t, find.text('Edit entry details'));
        await tap(t, find.text('Talks: Second talk'));
        await t.enterText(
          find.byKey(const ValueKey('draft-title')),
          'Revised talk',
        );
        await tap(t, find.text('Review details'));
        await tap(t, find.text('Save details'));
        await tap(t, find.text('Sync résumé from profile'));
        await wait(t, find.text('Add: Workshop project'));
        await tap(t, find.text('Apply sync'));
        await showDraftActions();
        await tap(t, find.text('Edit entry details'));
        await tap(t, find.text('Projects: Workshop project'));
        await t.enterText(
          find.byKey(const ValueKey('draft-name')),
          'Private workshop',
        );
        await tap(t, find.text('Edit linked skills'));
        await tap(t, find.text('Hide all skills'));
        await tap(t, find.text('Use selection'));
        await tap(t, find.text('Review details'));
        await tap(t, find.text('Save details'));
        await settle(t);
        await t.pageBack();
        await settle(t);
        await tap(t, find.text('Resume'));
        await wait(t, find.text('Accessibility Specialist').first);
      },
    );
    return;
  }

  testWidgets(
    'Find: inspect, save, draft, generate, edit, export and record first send',
    (t) async {
      await launch(t);
      await tap(t, find.text('Find'));
      await wait(t, find.text('83% match'));
      await tap(t, find.text('Full posting'));
      expect(find.text('Design accessible products.'), findsOneWidget);
      await tap(t, find.text('Save'));
      await wait(t, find.text('Saved to your shared library.'));
      await tap(t, find.text('Saved'));
      await tap(t, find.text('Start application'));
      await tap(t, find.text('Create draft'));
      await wait(t, find.text('Draft created from posting.'));
      final item = (await api.applications(
        device,
        profile,
      )).singleWhere((row) => row.company == 'Harbor Studio');
      expect(item.stage, DossierStage.draft);
      await tap(t, find.text('List'));
      await tap(t, find.text('Harbor Studio'));
      await tap(t, find.text('Application facts'));
      await wait(t, find.text('No facts yet.'));
      await t.binding.handlePopRoute();
      await settle(t);
      const kind = DocumentKind.coverLetter;
      await tap(t, find.text('Generate Cover letter'));
      await tap(t, find.text('Start'));
      final letter = find.text('Cover letter');
      final check = find.text('Check status');
      for (var i = 0; i < 60 && letter.evaluate().isEmpty; i++) {
        await t.pump(const Duration(milliseconds: 250));
        if (check.evaluate().isNotEmpty) await tap(t, check);
      }
      await tap(t, letter);
      final original = find.text('Interested in this role.');
      await wait(t, original);
      final paragraph = find
          .ancestor(of: original, matching: find.byType(PaperCard))
          .first;
      await tap(t, find.descendant(of: paragraph, matching: find.text('Edit')));
      const replacement = 'I design accessible products.';
      await t.enterText(
        find.descendant(of: paragraph, matching: find.byType(TextFormField)),
        replacement,
      );
      await t.pump();
      await tap(t, find.descendant(of: paragraph, matching: find.text('Save')));
      await wait(t, find.widgetWithText(PaperCard, replacement));
      expect(find.byType(TextFormField), findsNothing);
      final updated = await api.document(device, profile, item.id, kind);
      expect(updated.units!.map((u) => u.text), contains(replacement));
      await tap(t, find.text('Preview PDF'));
      await wait(t, find.textContaining('Page 1 of '));
      final pdf = t.widget<PdfProof>(find.byType(PdfProof)).bytes;
      expect(ascii.decode(pdf.take(5).toList()), '%PDF-');
      expect(find.text('Page could not be displayed.'), findsNothing);
      await tap(t, find.byType(CloseButton));
      await tap(t, find.text('Close'));
      await tap(t, find.byTooltip('Change stage for Harbor Studio'));
      // The busy indicator runs until the user chooses a channel.
      await t.tap(find.widgetWithText(PopupMenuItem<DossierStage>, 'Sent'));
      final portal = find.text('Company portal').hitTestable();
      for (var i = 0; i < 50 && portal.evaluate().isEmpty; i++) {
        await t.pump(const Duration(milliseconds: 100));
      }
      await t.tap(portal);
      await settle(t);
      final ready = (await api.applications(
        device,
        profile,
      )).singleWhere((row) => row.id == item.id);
      expect(ready.stage, DossierStage.sent);
    },
  );
  testWidgets(
    'Track without AI: create sent with note and reopen after recreation',
    (t) async {
      await launch(t);
      await tap(t, find.byTooltip('New application'));
      await tap(t, find.text('Just track it'));
      Future<void> enter(String key, String value) async {
        final field = find.byKey(ValueKey('track-$key'));
        await t.ensureVisible(field);
        await t.enterText(field, value);
        await t.pump();
      }

      await enter('company', 'Native Tracking');
      await enter('role', 'Engineer');
      await tap(t, find.byType(DropdownButtonFormField<DossierStage>));
      await tap(t, find.text('Sent'));
      await enter('sentOn', '2025-01-01');
      await enter('note', 'Follow up soon');
      transport.loseNextCreate = true;
      await tap(t, find.text('Save application'));
      await tap(t, find.text('Retry same request'));
      await wait(t, find.text('List'));
      expect(transport.attempts, hasLength(2));
      expect(transport.attempts.first.$1, isNotEmpty);
      expect(transport.attempts.last, transport.attempts.first);
      await tap(t, find.text('List'));
      await wait(t, find.text('Native Tracking'));
      await launch(t);
      await tap(t, find.text('List'));
      await tap(t, find.textContaining('Native Tracking'));
      await wait(t, find.text('Application facts'));
      final app = (await api.applications(
        device,
        profile,
      )).singleWhere((a) => a.company == 'Native Tracking');
      expect(app.stage, DossierStage.sent);
      expect(
        (await api.activity(
          device,
          profile,
          app.id,
        )).entries.map((e) => e.text),
        contains('Follow up soon'),
      );
    },
  );
  testWidgets('Prepare: revisit the same round after reading the resume', (
    t,
  ) async {
    await launch(t);
    await tap(t, find.text('Today'));
    await tap(t, find.text('Example Co').first);
    final history = find.text('Notes, interviews and history');
    await tap(t, history);
    final activity = await api.activity(device, profile, application);
    final round = activity.entries.singleWhere((e) => e.kind == 'ROUND');
    expect(round.prep.single.done, isFalse);
    final check = find.byKey(ValueKey('prep-${round.id}-0'));
    await tap(t, check);
    await wait(t, find.textContaining('Completed '));
    await tap(t, find.byTooltip('Close activity'));
    await tap(t, find.text('Resume'));
    await wait(t, find.textContaining('Calm tools for complex work.'));
    await tap(t, history);
    await wait(t, check);
    expect(t.widget<CheckboxListTile>(check).value, isTrue);
    final after = await api.activity(device, profile, application);
    expect(
      after.entries.singleWhere((e) => e.id == round.id).prep.single.done,
      isTrue,
    );
  });
  testWidgets('Respond: save and reopen an edited reply without dispatch', (
    t,
  ) async {
    await launch(t);
    await tap(t, find.text('Inbox'));
    await tap(t, find.text('Example Co'));
    await tap(t, find.text('Draft latest reply'));
    await wait(t, find.text('Reply draft'));
    expect(find.textContaining('hiring@example.test'), findsWidgets);
    await t.enterText(
      find.widgetWithText(TextFormField, 'Your reply'),
      'Tuesday works.',
    );
    await t.pump();
    // Never overwrite the test machine's clipboard.
    String? copied;
    t.binding.defaultBinaryMessenger.setMockMethodCallHandler(
      SystemChannels.platform,
      (call) async {
        if (call.method == 'Clipboard.setData') copied = call.arguments['text'];
        return null;
      },
    );
    try {
      await tap(t, find.text('Copy reply'));
      expect(copied, 'Tuesday works.');
    } finally {
      t.binding.defaultBinaryMessenger.setMockMethodCallHandler(
        SystemChannels.platform,
        null,
      );
    }
    await tap(t, find.text('Save draft'));
    await wait(t, find.textContaining('Reply saved in Vitae'));
    expect(
      (await api.openReply(device, profile, application))!.body,
      'Tuesday works.',
    );
  });
  testWidgets(
    'Personalize: persist local appearance without changing resume layout',
    (t) async {
      final before = await api.document(
        device,
        profile,
        application,
        DocumentKind.resume,
      );
      final preview = await launch(t);
      await tap(t, find.byTooltip('Profile sections'));
      await tap(t, find.text('Appearance'));
      expect(find.text('Jane Doe'), findsNothing);
      final initial = preview.settings;
      await tap(t, find.text('Heavier text'));
      expect(preview.settings.heavierText, isTrue);
      await t.binding.handlePopRoute();
      await settle(t);
      expect(preview.settings, same(initial));
      await tap(t, find.byTooltip('Profile sections'));
      await tap(t, find.text('Appearance'));
      await tap(t, find.text('Dark'));
      await tap(t, find.byType(DropdownButtonFormField<String>).first);
      await tap(t, find.text('Lora').hitTestable());
      await tap(t, find.text('Heavier text'));
      await tap(t, find.byType(Slider));
      await tap(t, find.text('Save'));
      final controller = await launch(t);
      expect(controller.settings.themeMode, DossierThemeMode.dark);
      expect(controller.settings.headingFont, 'Lora');
      expect(controller.settings.heavierText, isTrue);
      expect(controller.settings.textScale, closeTo(1.1, 0.01));
      final after = await api.document(
        device,
        profile,
        application,
        DocumentKind.resume,
      );
      expect(after.themeId, before.themeId);
      expect(after.revision, before.revision);
    },
  );
  testWidgets('Offline sync recovers without demo data or a new pairing', (
    t,
  ) async {
    await launch(t);
    transport.offline = true;
    await tap(t, find.byTooltip('Sync now'));
    await wait(t, find.textContaining('Could not sync'));
    expect(find.textContaining('Northstar Health'), findsNothing);
    transport.offline = false;
    await tap(t, find.text('Retry'));
    await tap(t, find.text('List'));
    await wait(t, find.text('Example Co'));
    expect(transport.attempts, isEmpty);
  });
  testWidgets('Permission boundaries reject writes and cross-profile data', (
    t,
  ) async {
    final reader = Device(origin, config['reader']);
    final session = await api.session(reader);
    expect(session['capabilities']['applications.create'], isNot(true));
    Matcher status(int code) =>
        throwsA(isA<LiveError>().having((e) => e.status, 'HTTP', code));
    await expectLater(
      api.create(reader, profile, 'Forbidden', 'Role', draftKey()),
      status(403),
    );
    await expectLater(api.activity(device, 'other', application), status(404));
    await expectLater(
      api.session(Device(origin, config['expired'])),
      status(401),
    );
    await api.revoke(reader);
    await expectLater(api.session(reader), status(401));
    await expectLater(
      api.session(Device(origin, 'dossier_pat_invalid')),
      status(401),
    );
  });

  testWidgets('Workspace panels render with the live profile', (t) async {
    await launch(t);
    for (final entry in {
      'Posting library': 'Sort and filter',
      'Recurring searches': 'Check portal coverage in Vitae',
      'Add a missing skill': 'Add a skill from this gap',
      'Dashboard and search settings': 'Workspace preferences',
    }.entries) {
      await tap(t, find.byTooltip('Profile sections'));
      await tap(t, find.text(entry.key));
      await wait(t, find.text(entry.value));
      await t.binding.handlePopRoute();
      await settle(t);
    }
  });
}
