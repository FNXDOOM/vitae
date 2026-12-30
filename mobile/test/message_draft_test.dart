import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/message_draft.dart';

void main() {
  final revision = 'b' * 64;
  late List<http.Request> writes;
  setUp(() => writes = []);

  for (final failed in [false, true]) {
    testWidgets(
      failed
          ? 'failed generation preserves manual editing and blocks resubmission'
          : 'a lost draft start is recoverable read-only without another POST',
      (t) async {
        FlutterSecureStorage.setMockInitialValues({});
        addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
        var done = false;
        const stamp = '2026-12-30T10:00:00Z';
        final api = LiveApi(
          'https://example.test',
          client: MockClient((r) async {
            if (r.url.path.endsWith('/message-draft')) {
              return http.Response(
                jsonEncode({
                  'profileId': 'p',
                  'applicationId': 'app',
                  'revision': revision,
                  'draft': {
                    'kind': 'accept',
                    'subject': 'Offer',
                    'to': 'jobs@example.test',
                    'body': done ? 'New wording' : 'Previous wording',
                  },
                }),
                200,
              );
            }
            expect(
              r.url.path,
              '/api/mobile/v1/applications/app/message-writing',
            );
            if (r.method == 'POST') {
              writes.add(r);
              expect(jsonDecode(r.body), {
                'confirm': true,
                'kind': 'accept',
                'draftRevision': revision,
                'expectedApplicationRevision': stamp,
              });
              throw http.ClientException('lost');
            }
            expect(
              r.headers['Idempotency-Key'],
              writes.single.headers['Idempotency-Key'],
            );
            if (failed) {
              return http.Response(
                '{"jobId":"job_msg_test","status":"FAILED"}',
                200,
              );
            }
            done = true;
            return http.Response(
              '{"jobId":"job_msg_test","status":"DONE"}',
              200,
            );
          }),
        );
        addTearDown(api.close);
        Future<void> show(String id, bool writable) async {
          await t.pumpWidget(const SizedBox.shrink());
          await t.pumpWidget(
            MaterialApp(
              home: MessageDraftDialog(
                api: api,
                device: Device(api.origin, 'fixture', deviceId: id),
                profile: 'p',
                app: 'app',
                writable: writable,
                current: () => true,
                status: true,
                revision: writable ? stamp : null,
                kinds: const ['accept', 'more', 'decline'],
              ),
            ),
          );
          await t.pumpAndSettle();
        }

        Future<void> press(String label) async {
          await t.ensureVisible(find.text(label));
          await t.pumpAndSettle();
          await t.tap(find.text(label));
          await t.pumpAndSettle();
        }

        await show('one', true);
        await press('Draft an acceptance');
        await press('Cancel');
        expect(writes, isEmpty);
        await press('Draft an acceptance');
        await press('Create draft');
        expect(find.text('Find draft request'), findsOneWidget);
        await show('two', false);
        expect(find.text('Find draft request'), findsNothing);
        await show('one', failed);
        await press('Find draft request');
        expect(
          find.text(failed ? 'Previous wording' : 'New wording'),
          findsOneWidget,
        );
        expect(
          t.widget<TextField>(find.byType(TextField).last).readOnly,
          !failed,
        );
        expect(find.text('Draft an acceptance'), findsNothing);
        expect(writes, hasLength(1));
      },
    );
  }
  Future<void> open(
    WidgetTester t, {
    bool writable = true,
    String profile = 'p',
    List<int> results = const [204],
  }) async {
    const server = 'https://example.test';
    final api = LiveApi(
      server,
      client: MockClient((request) async {
        expect(
          request.url.path,
          '/api/mobile/v1/applications/app/message-draft',
        );
        expect(request.url.queryParameters, {'profileId': 'p'});
        if (request.method == 'GET') {
          return http.Response(
            jsonEncode({
              'profileId': profile,
              'applicationId': 'app',
              'revision': revision,
              'draft': {
                'kind': 'accept',
                'to': 'jobs@example.test',
                'subject': 'Offer',
                'body': 'Thank you.',
              },
            }),
            200,
          );
        }
        writes.add(request);
        return http.Response('', results[writes.length - 1]);
      }),
    );
    addTearDown(api.close);
    await t.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () => showDialog<String>(
              context: context,
              builder: (_) => MessageDraftDialog(
                api: api,
                device: Device(api.origin, 'fixture'),
                app: 'app',
                profile: 'p',
                writable: writable,
                current: () => true,
              ),
            ),
            child: const Text('Open'),
          ),
        ),
      ),
    );
    await t.tap(find.text('Open'));
    await t.pumpAndSettle();
  }

  Future<void> press(WidgetTester t, String label) async {
    await t.tap(find.text(label));
    await t.pumpAndSettle();
  }

  testWidgets('lost acknowledgement retries only the same body and key', (
    t,
  ) async {
    await open(t, results: [503, 409, 204]);
    await t.enterText(find.byType(TextField).last, 'Updated reply');
    await t.pumpAndSettle();
    expect(find.text('I sent it'), findsNothing);
    await press(t, 'Save message');
    expect(t.widget<TextField>(find.byType(TextField).last).readOnly, isTrue);
    await press(t, 'Retry change');
    await press(t, 'Retry change');
    expect(writes, hasLength(3));
    final key = writes.first.headers['Idempotency-Key'];
    expect(key, isNotEmpty);
    for (final request in writes) {
      expect(request.headers['Idempotency-Key'], key);
      expect(request.body, writes.first.body);
      expect(jsonDecode(request.body), {
        'action': 'save',
        'revision': revision,
        'subject': 'Offer',
        'body': 'Updated reply',
      });
    }
    expect(find.byType(MessageDraftDialog), findsNothing);
  });
  testWidgets('stale save keeps text and guards against accidental close', (
    t,
  ) async {
    await open(t, results: [409]);
    await t.enterText(find.byType(TextField).last, 'Unsaved reply');
    await t.pumpAndSettle();
    await press(t, 'Save message');
    expect(find.textContaining('Copy your edits'), findsOneWidget);
    await t.binding.handlePopRoute();
    await t.pumpAndSettle();
    await press(t, 'Cancel');
    expect(find.text('Unsaved reply'), findsOneWidget);
    expect(writes, hasLength(1));
  });
  testWidgets('discard requires confirmation and omits content', (t) async {
    await open(t);
    await press(t, 'I sent it');
    await press(t, 'Cancel');
    await press(t, 'Discard message');
    expect(writes, isEmpty);
    await press(t, 'Confirm discard');
    expect(jsonDecode(writes.single.body), {
      'action': 'discard',
      'revision': revision,
    });
  });
  testWidgets('read-only pairing can copy but cannot edit', (t) async {
    await open(t, writable: false);
    expect(find.text('Thank you.'), findsOneWidget);
    expect(
      t.widgetList<TextField>(find.byType(TextField)).every((e) => e.readOnly),
      isTrue,
    );
    expect(find.text('I sent it'), findsNothing);
    expect(find.text('Discard message'), findsNothing);
  });
  testWidgets('refuses a response for a different profile', (t) async {
    await open(t, profile: 'other');
    expect(find.text('Thank you.'), findsNothing);
    expect(find.text('Reload'), findsOneWidget);
  });
}
