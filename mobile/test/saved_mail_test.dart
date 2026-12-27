import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/demo_data.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/design/tokens.dart';
import 'package:vitae_mobile/features/saved_mail.dart';

const _origin = 'https://dossier.example';
const _profile = 'profile-1';
const _application = 'app-1';
const _applicationRevision = 'application-revision-1';
const _messageId = 'mail-1';
const _messageRevision = 'message-revision-1';

ApplicationItem _applicationItem({String? revision = _applicationRevision}) =>
    ApplicationItem(
      id: _application,
      company: 'Acme',
      role: 'Designer',
      stage: DossierStage.sent,
      revision: revision,
    );

class _MailFixture {
  _MailFixture({required this.linked});

  bool linked;
  bool handled = false;
  bool dismissed = false;
  final failures = <int>[];
  final reads = <http.Request>[];
  final writes = <http.Request>[];

  LiveApi api() => LiveApi(_origin, client: MockClient(_respond));

  Future<http.Response> _respond(http.Request request) async {
    expect(request.url.path, '/api/mobile/v1/inbox/messages');
    expect(request.url.queryParameters['profileId'], _profile);
    expect(request.headers['Authorization'], 'Bearer device-token');

    if (request.method == 'GET') {
      reads.add(request);
      final requestedLinked = request.url.queryParameters['view'] == 'linked';
      final includeMessage = !dismissed && requestedLinked == linked;
      return http.Response(
        jsonEncode({
          'profileId': _profile,
          'items': [
            if (includeMessage)
              {
                'id': _messageId,
                'revision': _messageRevision,
                'applicationId': linked ? _application : null,
                'handled': handled,
                'subject': 'Interview with Acme',
                'body': 'The interview is scheduled for Tuesday.',
                'from': 'recruiting@acme.example',
                'sentAt': '2026-12-24T10:11:12Z',
              },
          ],
          'nextCursor': null,
        }),
        200,
      );
    }

    expect(request.method, 'POST');
    writes.add(request);
    if (failures.isNotEmpty) return http.Response('', failures.removeAt(0));
    final body = jsonDecode(request.body) as Map<String, dynamic>;
    switch (body['action']) {
      case 'MOVE':
        break;
      case 'HANDLE':
        handled = true;
      case 'REOPEN':
        handled = false;
      case 'UNLINK':
        linked = false;
      case 'LINK':
        linked = true;
      case 'DISMISS':
        dismissed = true;
      default:
        throw StateError('Unexpected saved-mail action: ${body['action']}');
    }
    return http.Response('', 204);
  }
}

Future<void> _open(
  WidgetTester tester,
  _MailFixture fixture, {
  String? applicationRevision = _applicationRevision,
  bool move = false,
}) async {
  final api = fixture.api();
  addTearDown(api.close);
  await tester.pumpWidget(
    MaterialApp(
      home: SavedMail(
        key: ObjectKey(fixture),
        canMove: move,
        api: api,
        device: Device(Uri.parse(_origin), 'device-token'),
        profile: _profile,
        applications: [
          _applicationItem(revision: applicationRevision),
          if (move)
            ApplicationItem(
              id: 'app-2',
              company: 'Studio',
              role: 'Artist',
              stage: DossierStage.sent,
              revision: 'destination',
            ),
        ],
      ),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> _tap(WidgetTester tester, Finder finder) async {
  await tester.ensureVisible(finder.last);
  await tester.tap(finder.last);
  await tester.pumpAndSettle();
}

Future<void> _openUnlinked(WidgetTester tester) async {
  await _tap(tester, find.byType(SwitchListTile));
  expect(find.text('Shared across all profiles'), findsOneWidget);
}

Future<void> _confirm(WidgetTester tester) async {
  await _tap(tester, find.text('Confirm'));
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  testWidgets(
    'uncertain saved mail retries reuse the confirmed move until a conflict',
    (tester) async {
      final fixture = _MailFixture(linked: true);
      fixture.failures.addAll([408, 429, 409]);
      await _open(tester, fixture, move: true);
      await _tap(tester, find.text('Interview with Acme'));
      await _tap(tester, find.text('Move thread'));
      await _tap(tester, find.text('Studio · Artist'));
      await _confirm(tester);
      await _tap(tester, find.text('Retry update'));
      await _tap(tester, find.text('Retry update'));
      expect(find.text('Retry update'), findsNothing);
      expect(
        find.textContaining('Message or application changed'),
        findsOneWidget,
      );
      expect(fixture.writes, hasLength(3));
      expect(
        fixture.writes
            .map((r) => (r.headers['Idempotency-Key'], r.body))
            .toSet(),
        hasLength(1),
      );
    },
  );
  testWidgets('move requires both application revisions and confirmation', (
    tester,
  ) async {
    final fixture = _MailFixture(linked: true);
    await _open(tester, fixture, move: true);
    await _tap(tester, find.text('Interview with Acme'));
    await _tap(tester, find.text('Move thread'));
    await _tap(tester, find.text('Studio · Artist'));
    expect(fixture.writes, isEmpty);
    await _confirm(tester);
    expect(jsonDecode(fixture.writes.single.body), {
      'id': _messageId,
      'revision': _messageRevision,
      'action': 'MOVE',
      'applicationId': 'app-2',
      'applicationRevision': 'destination',
      'sourceId': _application,
      'sourceRevision': _applicationRevision,
    });
  });

  testWidgets('linked mail can be handled, reopened, then unlinked', (
    tester,
  ) async {
    final fixture = _MailFixture(linked: true);
    await _open(tester, fixture);

    await _tap(tester, find.text('Interview with Acme'));
    await _tap(tester, find.text('No reply needed'));
    expect(
      find.text('Mark this message as handled without sending a reply?'),
      findsOneWidget,
    );
    await _confirm(tester);

    expect(fixture.writes, hasLength(1));
    expect(jsonDecode(fixture.writes[0].body), {
      'id': _messageId,
      'revision': _messageRevision,
      'action': 'HANDLE',
      'applicationId': _application,
      'applicationRevision': _applicationRevision,
    });
    expect(fixture.writes[0].headers['Idempotency-Key'], isNotEmpty);
    expect(find.text('Interview with Acme'), findsOneWidget);

    await _tap(tester, find.text('Interview with Acme'));
    await _tap(tester, find.text('Reopen'));
    await _confirm(tester);
    expect(jsonDecode(fixture.writes[1].body), {
      'id': _messageId,
      'revision': _messageRevision,
      'action': 'REOPEN',
      'applicationId': _application,
      'applicationRevision': _applicationRevision,
    });

    await _tap(tester, find.text('Interview with Acme'));
    await _tap(tester, find.text('Unlink thread'));
    expect(
      find.text(
        'Move the entire thread to unlinked mail, shared across all profiles?',
      ),
      findsOneWidget,
    );
    await _confirm(tester);
    expect(jsonDecode(fixture.writes[2].body), {
      'id': _messageId,
      'revision': _messageRevision,
      'action': 'UNLINK',
      'applicationId': _application,
      'applicationRevision': _applicationRevision,
    });
    expect(find.text('No saved messages here.'), findsOneWidget);

    await _openUnlinked(tester);
    expect(find.text('Interview with Acme'), findsOneWidget);
    expect(
      fixture.reads.map((request) => request.url.queryParameters['view']),
      ['linked', 'linked', 'linked', 'linked', 'unlinked'],
    );
    expect(
      fixture.writes.every(
        (request) => request.headers['Idempotency-Key']?.isNotEmpty == true,
      ),
      isTrue,
    );
  });

  testWidgets(
    'unlinked mail links only after target selection and confirmation',
    (tester) async {
      final fixture = _MailFixture(linked: false);
      await _open(tester, fixture);
      await _openUnlinked(tester);
      await _tap(tester, find.text('Interview with Acme'));

      final link = find.widgetWithText(FilledButton, 'Link thread');
      expect(tester.widget<FilledButton>(link).onPressed, isNull);
      await tester.tap(find.byType(DropdownButtonFormField<ApplicationItem>));
      await tester.pumpAndSettle();
      await _tap(tester, find.text('Acme · Designer'));
      expect(tester.widget<FilledButton>(link).onPressed, isNotNull);

      await _tap(tester, link);
      expect(fixture.writes, isEmpty);
      await _tap(tester, find.text('Cancel'));
      expect(fixture.writes, isEmpty);
      expect(find.text('Interview with Acme'), findsOneWidget);

      await _tap(tester, link);
      await _confirm(tester);
      expect(fixture.writes, hasLength(1));
      expect(jsonDecode(fixture.writes.single.body), {
        'id': _messageId,
        'revision': _messageRevision,
        'action': 'LINK',
        'applicationId': _application,
        'applicationRevision': _applicationRevision,
      });
      expect(fixture.writes.single.headers['Idempotency-Key'], isNotEmpty);
      expect(find.text('No saved messages here.'), findsOneWidget);
    },
  );

  testWidgets(
    'dismiss cancellation does not write; confirmation dismisses mail',
    (tester) async {
      final fixture = _MailFixture(linked: false);
      await _open(tester, fixture);
      await _openUnlinked(tester);
      await _tap(tester, find.text('Interview with Acme'));

      await _tap(tester, find.text('Not job-related'));
      expect(
        find.textContaining('Permanently remove this message’s content'),
        findsOneWidget,
      );
      await _tap(tester, find.text('Cancel'));
      expect(fixture.writes, isEmpty);
      expect(find.text('Interview with Acme'), findsOneWidget);

      await _tap(tester, find.text('Not job-related'));
      await _confirm(tester);
      expect(fixture.writes, hasLength(1));
      expect(jsonDecode(fixture.writes.single.body), {
        'id': _messageId,
        'revision': _messageRevision,
        'action': 'DISMISS',
      });
      expect(fixture.writes.single.headers['Idempotency-Key'], isNotEmpty);
      expect(find.text('No saved messages here.'), findsOneWidget);
    },
  );

  testWidgets('mail writes stay unavailable without a current app revision', (
    tester,
  ) async {
    final unlinkedFixture = _MailFixture(linked: false);
    await _open(tester, unlinkedFixture, applicationRevision: null);
    await _openUnlinked(tester);
    await _tap(tester, find.text('Interview with Acme'));
    await tester.tap(find.byType(DropdownButtonFormField<ApplicationItem>));
    await tester.pumpAndSettle();
    await _tap(tester, find.text('Acme · Designer'));

    final link = find.widgetWithText(FilledButton, 'Link thread');
    expect(tester.widget<FilledButton>(link).onPressed, isNull);
    expect(unlinkedFixture.writes, isEmpty);

    final linkedFixture = _MailFixture(linked: true);
    await _open(tester, linkedFixture, applicationRevision: null);
    await _tap(tester, find.text('Interview with Acme'));
    expect(
      find.text('Close and refresh your applications to manage this message.'),
      findsOneWidget,
    );
    expect(find.text('No reply needed'), findsNothing);
    expect(find.text('Reopen'), findsNothing);
    expect(find.text('Unlink thread'), findsNothing);
    expect(linkedFixture.writes, isEmpty);
  });
}
