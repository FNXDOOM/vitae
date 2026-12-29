import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/message_draft.dart';

void main() {
  final revision = 'b' * 64;
  late List<http.Request> writes;
  setUp(() => writes = []);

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
