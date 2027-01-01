import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/notification_channels.dart';

const origin = 'https://vitae.example';
const scope = 'web_0123456789abcdef0123456789abcdef';
const channelsPath = '/api/browser/v1/notification-channels';
const testPath = '/api/browser/v1/notification-test';
const publicWarning =
    'Anyone who knows this topic can read these messages. Use a hard-to-guess topic or an access token.';
const testRetryNote =
    'Retry uses the original request key to avoid sending a duplicate.';
const testUnconfirmed =
    'Delivery unconfirmed. Retry this request here or check the receiver before starting a new test.';
const testConflict =
    'The channel is busy, has changed, or cannot send to this destination. Reload and check the receiver before starting a new test.';
const testFailed =
    'The test sample to "Work email" failed. Check the saved destination and delivery log.';
const testUnknown =
    'Delivery unconfirmed for "Work email". Vitae won’t resend automatically. Check the receiver before starting a new test.';

Json channelJson({
  String id = 'c-email',
  String name = 'Work email',
  String type = 'EMAIL',
  String? revision,
  bool hasSecret = true,
  int deliveries = 0,
  int active = 0,
}) => {
  'id': id,
  'name': name,
  'type': type,
  'revision': revision ?? 'b' * 64,
  'hasSecret': hasSecret,
  'deliveries': deliveries,
  'active': active,
};

Json listState({List<Json>? channels, String? revision}) => {
  'revision': revision ?? 'a' * 64,
  'channels': channels ?? <Json>[],
};

Json applyPost(
  Json state,
  Json body, {
  required String channelRevision,
  String? listRevision,
}) {
  final channels = (state['channels'] as List).cast<Json>();
  final secret = body['secret'];
  switch (body['action']) {
    case 'create':
      return {
        'revision': listRevision ?? state['revision'],
        'channels': [
          ...channels,
          {
            'id': 'c-${channels.length + 1}',
            'name': body['name'],
            'type': body['type'],
            'revision': channelRevision,
            'hasSecret':
                body['type'] == 'WEBHOOK' ||
                (secret is Json && secret['action'] == 'set'),
            'deliveries': 0,
            'active': 0,
          },
        ],
      };
    case 'update':
      return {
        'revision': listRevision ?? state['revision'],
        'channels': [
          for (final item in channels)
            if (item['id'] == body['id'])
              {
                ...item,
                'name': body['name'],
                'revision': channelRevision,
                'hasSecret': item['type'] == 'WEBHOOK'
                    ? item['hasSecret']
                    : secret is Json && secret['action'] == 'set'
                    ? true
                    : secret is Json && secret['action'] == 'clear'
                    ? false
                    : item['hasSecret'],
              }
            else
              item,
        ],
      };
    case 'delete':
      return {
        'revision': listRevision ?? state['revision'],
        'channels': [
          for (final item in channels)
            if (item['id'] != body['id']) item,
        ],
      };
  }
  throw StateError('Unexpected action ${body['action']}');
}

MockClient channelClient({
  required Json Function() state,
  required List<http.Request> gets,
  required List<({Json body, String key})> posts,
  required Future<http.Response> Function(Json body, String key, int call)
  onPost,
}) => MockClient((request) async {
  if (request.url.path == '/api/browser/v1/session') {
    return http.Response(jsonEncode({'id': scope}), 200);
  }
  expect(request.url.origin, origin);
  expect(request.url.path, channelsPath);
  expect(request.url.query, isEmpty);
  expect(request.headers['X-Vitae-Web-Session'], scope);
  expect(request.headers.containsKey('Authorization'), isFalse);
  if (request.method == 'GET') {
    gets.add(request);
    return http.Response(jsonEncode(state()), 200);
  }
  expect(request.method, 'POST');
  expect(request.headers['content-type'], startsWith('application/json'));
  final body = jsonDecode(request.body) as Json;
  final key = request.headers['idempotency-key'];
  expect(key, isNotNull);
  expect(key, isNotEmpty);
  posts.add((body: body, key: key!));
  return onPost(body, key, posts.length);
});

MockClient testSendClient({
  required Json Function() state,
  required List<http.Request> gets,
  required List<({Json body, String key})> tests,
  required Future<http.Response> Function(Json body, String key, int call)
  onTest,
}) => MockClient((request) async {
  if (request.url.path == '/api/browser/v1/session') {
    return http.Response(jsonEncode({'id': scope}), 200);
  }
  expect(request.url.origin, origin);
  expect(request.url.query, isEmpty);
  expect(request.headers['X-Vitae-Web-Session'], scope);
  expect(request.headers.containsKey('Authorization'), isFalse);
  if (request.url.path == channelsPath) {
    expect(request.method, 'GET');
    gets.add(request);
    return http.Response(jsonEncode(state()), 200);
  }
  expect(request.url.path, testPath);
  expect(request.method, 'POST');
  expect(request.headers['content-type'], startsWith('application/json'));
  final body = jsonDecode(request.body) as Json;
  final key = request.headers['idempotency-key'];
  expect(key, isNotNull);
  expect(key, isNotEmpty);
  tests.add((body: body, key: key!));
  return onTest(body, key, tests.length);
});

Future<({LiveApi api, Device device})> browserFixture(MockClient client) async {
  final api = LiveApi(origin, client: client);
  addTearDown(api.close);
  final device = await api.browserSession();
  return (api: api, device: device);
}

Future<void> pumpScreen(
  WidgetTester tester,
  LiveApi api,
  Device device, {
  Size size = const Size(360, 760),
  bool testSends = false,
}) async {
  await tester.binding.setSurfaceSize(size);
  addTearDown(() => tester.binding.setSurfaceSize(null));
  await tester.pumpWidget(
    MaterialApp(
      home: NotificationChannelsScreen(
        api: api,
        device: device,
        testSends: testSends,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> revealKey(WidgetTester tester, String key) async {
  final finder = find.byKey(ValueKey(key));
  await tester.scrollUntilVisible(
    finder,
    150,
    scrollable: find.byType(Scrollable).first,
  );
  await tester.pumpAndSettle();
}

Future<void> tapKey(WidgetTester tester, String key) async {
  await revealKey(tester, key);
  await tester.tap(find.byKey(ValueKey(key)));
  await tester.pumpAndSettle();
}

Future<void> enterKey(WidgetTester tester, String key, String value) async {
  await revealKey(tester, key);
  await tester.enterText(find.byKey(ValueKey(key)), value);
  await tester.pump();
}

Future<void> expectTestButton(
  WidgetTester tester,
  String id, {
  required bool enabled,
}) async {
  final key = 'channel-test-$id';
  await revealKey(tester, key);
  final finder = find.byKey(ValueKey(key));
  expect(finder, findsOneWidget);
  final button = tester.widget<OutlinedButton>(finder);
  expect(
    button.onPressed == null,
    !enabled,
    reason: '$key enabled should be $enabled',
  );
}

Future<void> tapDialog(WidgetTester tester, String key) async {
  final finder = find.byKey(ValueKey(key));
  expect(finder, findsOneWidget);
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

String dialogText(WidgetTester tester) => tester
    .widgetList<Text>(
      find.descendant(
        of: find.byType(AlertDialog),
        matching: find.byType(Text),
      ),
    )
    .map((text) => text.data ?? text.textSpan?.toPlainText() ?? '')
    .join('\n');

void expectDialogHides(WidgetTester tester, List<String> forbidden) {
  final visible = dialogText(tester);
  for (final value in forbidden) {
    expect(visible, isNot(contains(value)), reason: 'dialog leaked $value');
  }
}

void expectTextNotRendered(WidgetTester tester, String needle) {
  for (final text in tester.widgetList<Text>(find.byType(Text))) {
    final rendered = text.data ?? text.textSpan?.toPlainText() ?? '';
    expect(rendered, isNot(contains(needle)), reason: 'rendered $needle');
  }
  for (final editable in tester.widgetList<EditableText>(
    find.byType(EditableText),
  )) {
    expect(
      editable.controller.text,
      isNot(contains(needle)),
      reason: 'editable text kept $needle',
    );
  }
}

void main() {
  testWidgets(
    'lists channels browser-only and blocks deletion while deliveries are active',
    (tester) async {
      final state = listState(
        channels: [
          channelJson(deliveries: 5),
          channelJson(
            id: 'c-hook',
            name: 'Ops webhook',
            type: 'WEBHOOK',
            revision: 'c' * 64,
            deliveries: 2,
            active: 1,
          ),
        ],
      );
      final gets = <http.Request>[];
      final posts = <({Json body, String key})>[];
      final client = channelClient(
        state: () => state,
        gets: gets,
        posts: posts,
        onPost: (body, key, call) async => http.Response('', 204),
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device);

      expect(find.text('Notification channels'), findsOneWidget);
      expect(
        find.text('Changes apply to all profiles and are saved one at a time.'),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('channel-legacy-note')), findsOneWidget);
      expect(
        find.text(
          'Saved destination settings are not returned. Replacements need complete destination details.',
        ),
        findsOneWidget,
      );
      expect(
        find.text('Email · 5 deliveries · No active deliveries'),
        findsOneWidget,
      );
      expect(find.text('Work email'), findsOneWidget);
      expect(
        tester
            .widget<FilledButton>(find.byKey(const ValueKey('channel-add')))
            .onPressed,
        isNotNull,
      );
      expect(
        tester
            .widget<OutlinedButton>(
              find.byKey(const ValueKey('channel-edit-c-email')),
            )
            .onPressed,
        isNotNull,
      );
      expect(
        tester
            .widget<OutlinedButton>(
              find.byKey(const ValueKey('channel-delete-c-email')),
            )
            .onPressed,
        isNotNull,
      );

      await revealKey(tester, 'channel-delete-c-hook');
      expect(find.text('Ops webhook'), findsOneWidget);
      expect(
        find.text('Webhook · 2 deliveries · 1 active delivery'),
        findsOneWidget,
      );
      expect(
        tester
            .widget<OutlinedButton>(
              find.byKey(const ValueKey('channel-edit-c-hook')),
            )
            .onPressed,
        isNotNull,
      );
      expect(
        tester
            .widget<OutlinedButton>(
              find.byKey(const ValueKey('channel-delete-c-hook')),
            )
            .onPressed,
        isNull,
      );
      expect(
        find.text(
          '1 active delivery blocks deletion and changing the destination or secret. Renaming is allowed.',
        ),
        findsOneWidget,
      );
      expect(gets, hasLength(1));
      expect(posts, isEmpty);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('refuses non-browser devices without requests', (tester) async {
    var requests = 0;
    final client = MockClient((request) async {
      requests += 1;
      return http.Response('', 500);
    });
    final api = LiveApi(origin, client: client);
    addTearDown(api.close);
    final device = Device(Uri.parse(origin), 'device-token');
    await pumpScreen(tester, api, device);

    expect(requests, 0);
    expect(find.text('Notification channels'), findsOneWidget);
    expect(
      find.text(
        'Notification channels are available only in the signed-in web app.',
      ),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('channel-add')), findsNothing);
    expect(find.byKey(const ValueKey('channel-reload')), findsNothing);
    expect(find.byKey(const ValueKey('channel-retry')), findsNothing);
    expect(
      tester
          .widget<IconButton>(find.byKey(const ValueKey('channel-refresh')))
          .onPressed,
      isNull,
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'create validates enabled form, cancels safely, and saves exact body without exposing secrets',
    (tester) async {
      var state = listState();
      final gets = <http.Request>[];
      final posts = <({Json body, String key})>[];
      final client = channelClient(
        state: () => state,
        gets: gets,
        posts: posts,
        onPost: (body, key, call) async {
          state = applyPost(state, body, channelRevision: 'b' * 64);
          return http.Response('', 204);
        },
      );
      final fixture = await browserFixture(client);
      await pumpScreen(
        tester,
        fixture.api,
        fixture.device,
        size: const Size(320, 640),
      );

      await tapKey(tester, 'channel-add');
      expect(find.text('New channel'), findsOneWidget);
      expect(
        tester
            .widget<FilledButton>(find.byKey(const ValueKey('channel-submit')))
            .onPressed,
        isNotNull,
      );

      await tapKey(tester, 'channel-submit');
      expect(find.text('Enter a name up to 60 characters.'), findsOneWidget);
      expect(posts, isEmpty);
      expect(find.byType(AlertDialog), findsNothing);

      await enterKey(tester, 'channel-name', 'Alerts');
      await tapKey(tester, 'channel-submit');
      expect(
        find.text('Enter the SMTP server (up to 253 characters).'),
        findsOneWidget,
      );

      await enterKey(tester, 'channel-host', 'smtp.example.com');
      await enterKey(tester, 'channel-port', '70000');
      await tapKey(tester, 'channel-submit');
      expect(find.text('Enter a port from 1 to 65535.'), findsOneWidget);

      await enterKey(tester, 'channel-port', '587');
      await enterKey(tester, 'channel-from', 'alice@example.com');
      await enterKey(tester, 'channel-to', 'not-an-email');
      await tapKey(tester, 'channel-submit');
      expect(find.text('Enter a valid To email address.'), findsOneWidget);

      await enterKey(tester, 'channel-to', 'bob@example.com');
      await enterKey(tester, 'channel-user', 'alice');
      await enterKey(tester, 'channel-secret', 's3cret-PW!');
      final secretField = tester.widget<TextField>(
        find.byKey(const ValueKey('channel-secret')),
      );
      expect(secretField.obscureText, isTrue);
      expect(secretField.enableSuggestions, isFalse);

      await tapKey(tester, 'channel-submit');
      expect(find.byType(AlertDialog), findsOneWidget);
      expect(find.text('Add "Alerts" for all profiles?'), findsOneWidget);
      expect(
        find.text('Creates a new Email channel for all profiles.'),
        findsOneWidget,
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('channel-confirm-host')))
            .data,
        'New SMTP password for smtp.example.com.',
      );
      expect(
        find.byKey(const ValueKey('channel-confirm-legacy')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('channel-confirm-scope')),
        findsOneWidget,
      );
      expectDialogHides(tester, ['s3cret-PW!']);
      expect(posts, isEmpty);

      await tapDialog(tester, 'channel-confirm-cancel');
      expect(find.byType(AlertDialog), findsNothing);
      expect(posts, isEmpty);
      expect(find.byKey(const ValueKey('channel-form')), findsOneWidget);
      expect(
        tester
            .widget<TextField>(find.byKey(const ValueKey('channel-name')))
            .controller!
            .text,
        'Alerts',
      );

      await tapKey(tester, 'channel-submit');
      await tapDialog(tester, 'channel-confirm');

      expect(posts, hasLength(1));
      expect(posts.single.body, {
        'action': 'create',
        'revision': 'a' * 64,
        'confirm': true,
        'type': 'EMAIL',
        'name': 'Alerts',
        'config': {
          'host': 'smtp.example.com',
          'port': 587,
          'user': 'alice',
          'from': 'alice@example.com',
          'to': 'bob@example.com',
        },
        'secret': {'action': 'set', 'value': 's3cret-PW!'},
      });
      expect(posts.single.key, isNotEmpty);
      expect(gets, hasLength(2));
      expect(find.byKey(const ValueKey('channel-form')), findsNothing);
      expect(find.byKey(const ValueKey('channel-retry')), findsNothing);
      expect(
        find.text('Channel "Alerts" added for all profiles.'),
        findsOneWidget,
      );
      expect(find.text('Alerts'), findsOneWidget);
      expect(
        find.text('Email · 0 deliveries · No active deliveries'),
        findsOneWidget,
      );
      expectTextNotRendered(tester, 's3cret-PW!');
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'ntfy creation requires HTTPS, warns for public topics, and hides the access token',
    (tester) async {
      var state = listState();
      final gets = <http.Request>[];
      final posts = <({Json body, String key})>[];
      final client = channelClient(
        state: () => state,
        gets: gets,
        posts: posts,
        onPost: (body, key, call) async {
          state = applyPost(state, body, channelRevision: 'b' * 64);
          return http.Response('', 204);
        },
      );
      final fixture = await browserFixture(client);
      await pumpScreen(
        tester,
        fixture.api,
        fixture.device,
        size: const Size(320, 640),
      );

      await tapKey(tester, 'channel-add');
      await tapKey(tester, 'channel-type-NTFY');
      await enterKey(tester, 'channel-name', 'Phone');
      await enterKey(tester, 'channel-server', 'http://ntfy.sh');
      await enterKey(tester, 'channel-topic', 'bad topic!');
      await tapKey(tester, 'channel-submit');
      expect(find.text('Enter an HTTPS ntfy server address.'), findsOneWidget);
      expect(posts, isEmpty);

      await enterKey(tester, 'channel-server', 'https://ntfy.sh');
      await tapKey(tester, 'channel-submit');
      expect(
        find.text('Enter a topic of 1–64 letters, digits, - or _.'),
        findsOneWidget,
      );

      await enterKey(tester, 'channel-topic', 'alerts_1');
      await tapKey(tester, 'channel-submit');
      expect(find.text('Add "Phone" for all profiles?'), findsOneWidget);
      expect(find.text(publicWarning), findsOneWidget);
      expect(
        find.byKey(const ValueKey('channel-confirm-ntfy-warning')),
        findsOneWidget,
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('channel-confirm-host')))
            .data,
        'Destination host: ntfy.sh.',
      );
      expectDialogHides(tester, ['https://ntfy.sh']);
      await tapDialog(tester, 'channel-confirm-cancel');

      await enterKey(tester, 'channel-secret', 'tk_hidden_123');
      final secretField = tester.widget<TextField>(
        find.byKey(const ValueKey('channel-secret')),
      );
      expect(secretField.obscureText, isTrue);
      await tapKey(tester, 'channel-submit');
      expect(
        find.byKey(const ValueKey('channel-confirm-ntfy-warning')),
        findsNothing,
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('channel-confirm-host')))
            .data,
        'New access token for ntfy.sh.',
      );
      expectDialogHides(tester, ['tk_hidden_123', 'https://ntfy.sh']);

      await tapDialog(tester, 'channel-confirm');
      expect(posts, hasLength(1));
      expect(posts.single.body, {
        'action': 'create',
        'revision': 'a' * 64,
        'confirm': true,
        'type': 'NTFY',
        'name': 'Phone',
        'config': {'server': 'https://ntfy.sh', 'topic': 'alerts_1'},
        'secret': {'action': 'set', 'value': 'tk_hidden_123'},
      });
      expect(gets, hasLength(2));
      expect(
        find.text('Channel "Phone" added for all profiles.'),
        findsOneWidget,
      );
      expectTextNotRendered(tester, 'tk_hidden_123');
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'active deliveries block delete, destination, and secret changes but allow rename',
    (tester) async {
      var state = listState(channels: [channelJson(deliveries: 6, active: 2)]);
      final gets = <http.Request>[];
      final posts = <({Json body, String key})>[];
      final client = channelClient(
        state: () => state,
        gets: gets,
        posts: posts,
        onPost: (body, key, call) async {
          state = applyPost(state, body, channelRevision: 'c' * 64);
          return http.Response('', 204);
        },
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device);

      expect(
        tester
            .widget<OutlinedButton>(
              find.byKey(const ValueKey('channel-delete-c-email')),
            )
            .onPressed,
        isNull,
      );
      expect(
        find.text(
          '2 active deliveries block deletion and changing the destination or secret. Renaming is allowed.',
        ),
        findsOneWidget,
      );
      await tapKey(tester, 'channel-edit-c-email');
      expect(
        tester
            .widget<SwitchListTile>(
              find.byKey(const ValueKey('channel-replace')),
            )
            .onChanged,
        isNull,
      );
      expect(
        tester
            .widget<CheckboxListTile>(
              find.byKey(const ValueKey('channel-clear-secret')),
            )
            .onChanged,
        isNull,
      );
      expect(find.byKey(const ValueKey('channel-host')), findsNothing);
      expect(find.byKey(const ValueKey('channel-secret')), findsNothing);

      await enterKey(tester, 'channel-name', 'Still sending');
      await tapKey(tester, 'channel-submit');
      expect(
        find.text('Save changes to "Still sending" for all profiles?'),
        findsOneWidget,
      );
      expect(
        find.text('Renames the channel for all profiles.'),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('channel-confirm-host')), findsNothing);
      expect(
        find.byKey(const ValueKey('channel-confirm-no-destinations')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('channel-confirm-legacy')),
        findsOneWidget,
      );
      await tapDialog(tester, 'channel-confirm');

      expect(posts, hasLength(1));
      expect(posts.single.body, {
        'action': 'update',
        'id': 'c-email',
        'revision': 'b' * 64,
        'confirm': true,
        'name': 'Still sending',
        'secret': {'action': 'keep'},
      });
      expect(gets, hasLength(2));
      expect(
        find.text('Channel "Still sending" updated for all profiles.'),
        findsOneWidget,
      );
      await revealKey(tester, 'channel-delete-c-email');
      expect(find.text('Still sending'), findsOneWidget);
      expect(
        tester
            .widget<OutlinedButton>(
              find.byKey(const ValueKey('channel-delete-c-email')),
            )
            .onPressed,
        isNull,
      );
      expect(
        find.text(
          '2 active deliveries block deletion and changing the destination or secret. Renaming is allowed.',
        ),
        findsOneWidget,
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'editing omits config by default, clears a secret without config, and cancel leaves no change',
    (tester) async {
      var state = listState(channels: [channelJson(deliveries: 4)]);
      final gets = <http.Request>[];
      final posts = <({Json body, String key})>[];
      final client = channelClient(
        state: () => state,
        gets: gets,
        posts: posts,
        onPost: (body, key, call) async {
          state = applyPost(
            state,
            body,
            channelRevision: posts.length == 1 ? 'c' * 64 : 'd' * 64,
          );
          return http.Response('', 204);
        },
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device);

      await tapKey(tester, 'channel-edit-c-email');
      expect(find.text('Edit "Work email"'), findsOneWidget);
      expect(
        tester
            .widget<SwitchListTile>(
              find.byKey(const ValueKey('channel-replace')),
            )
            .value,
        isFalse,
      );
      expect(
        tester
            .widget<SwitchListTile>(
              find.byKey(const ValueKey('channel-replace')),
            )
            .onChanged,
        isNotNull,
      );
      expect(find.byKey(const ValueKey('channel-host')), findsNothing);
      expect(find.byKey(const ValueKey('channel-secret')), findsNothing);
      expect(
        tester
            .widget<CheckboxListTile>(
              find.byKey(const ValueKey('channel-clear-secret')),
            )
            .value,
        isFalse,
      );

      await enterKey(tester, 'channel-name', 'Alerts inbox');
      await tapKey(tester, 'channel-submit');
      expect(
        find.text('Save changes to "Alerts inbox" for all profiles?'),
        findsOneWidget,
      );
      expect(
        find.text('Renames the channel for all profiles.'),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('channel-confirm-host')), findsNothing);
      expect(
        find.byKey(const ValueKey('channel-confirm-no-destinations')),
        findsOneWidget,
      );
      await tapDialog(tester, 'channel-confirm');

      expect(posts, hasLength(1));
      expect(posts.first.body, {
        'action': 'update',
        'id': 'c-email',
        'revision': 'b' * 64,
        'confirm': true,
        'name': 'Alerts inbox',
        'secret': {'action': 'keep'},
      });
      expect(posts.first.body.containsKey('config'), isFalse);
      expect(
        find.text('Channel "Alerts inbox" updated for all profiles.'),
        findsOneWidget,
      );

      await tapKey(tester, 'channel-edit-c-email');
      await tapKey(tester, 'channel-clear-secret');
      expect(
        tester
            .widget<CheckboxListTile>(
              find.byKey(const ValueKey('channel-clear-secret')),
            )
            .value,
        isTrue,
      );
      await tapKey(tester, 'channel-submit');
      expect(find.text('Removes the saved SMTP password.'), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-confirm-host')), findsNothing);
      expect(
        find.byKey(const ValueKey('channel-confirm-no-destinations')),
        findsOneWidget,
      );
      await tapDialog(tester, 'channel-confirm');

      expect(posts, hasLength(2));
      expect(posts.last.body, {
        'action': 'update',
        'id': 'c-email',
        'revision': 'c' * 64,
        'confirm': true,
        'name': 'Alerts inbox',
        'secret': {'action': 'clear'},
      });
      expect(posts.last.body.containsKey('config'), isFalse);
      expect(gets, hasLength(3));

      await tapKey(tester, 'channel-edit-c-email');
      expect(find.byKey(const ValueKey('channel-clear-secret')), findsNothing);
      expect(find.text('No SMTP password is saved.'), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-secret')), findsNothing);
      await tapKey(tester, 'channel-replace');
      expect(
        find.byKey(const ValueKey('channel-replace-note')),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('channel-host')), findsOneWidget);
      await tapKey(tester, 'channel-form-cancel');
      expect(find.byKey(const ValueKey('channel-form')), findsNothing);
      expect(posts, hasLength(2));
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'replacing a non-webhook destination needs complete config and cannot keep the saved secret',
    (tester) async {
      var state = listState(channels: [channelJson(deliveries: 4)]);
      final gets = <http.Request>[];
      final posts = <({Json body, String key})>[];
      final client = channelClient(
        state: () => state,
        gets: gets,
        posts: posts,
        onPost: (body, key, call) async {
          state = applyPost(
            state,
            body,
            channelRevision: posts.length == 1 ? 'c' * 64 : 'd' * 64,
          );
          return http.Response('', 204);
        },
      );
      final fixture = await browserFixture(client);
      await pumpScreen(
        tester,
        fixture.api,
        fixture.device,
        size: const Size(320, 640),
      );

      await tapKey(tester, 'channel-edit-c-email');
      await tapKey(tester, 'channel-replace');
      expect(
        find.byKey(const ValueKey('channel-replace-note')),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('channel-host')), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-secret')), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-clear-secret')), findsNothing);

      await tapKey(tester, 'channel-submit');
      expect(
        find.text('Enter the SMTP server (up to 253 characters).'),
        findsOneWidget,
      );
      expect(posts, isEmpty);
      expect(find.byType(AlertDialog), findsNothing);

      await enterKey(tester, 'channel-host', 'smtp2.example.com');
      await enterKey(tester, 'channel-port', '465');
      await enterKey(tester, 'channel-user', 'me');
      await enterKey(tester, 'channel-from', 'me@example.com');
      await enterKey(tester, 'channel-to', 'you@example.com');
      await tapKey(tester, 'channel-submit');
      expect(
        find.text('Replaces the saved destination for all profiles.'),
        findsOneWidget,
      );
      expect(
        find.text(
          'Removes the saved SMTP password because the destination changes.',
        ),
        findsOneWidget,
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('channel-confirm-host')))
            .data,
        'New destination host: smtp2.example.com.',
      );
      expect(
        find.byKey(const ValueKey('channel-confirm-no-destinations')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('channel-confirm-legacy')),
        findsOneWidget,
      );
      await tapDialog(tester, 'channel-confirm');

      expect(posts, hasLength(1));
      expect(posts.first.body, {
        'action': 'update',
        'id': 'c-email',
        'revision': 'b' * 64,
        'confirm': true,
        'name': 'Work email',
        'secret': {'action': 'clear'},
        'config': {
          'host': 'smtp2.example.com',
          'port': 465,
          'user': 'me',
          'from': 'me@example.com',
          'to': 'you@example.com',
        },
      });

      await tapKey(tester, 'channel-edit-c-email');
      await tapKey(tester, 'channel-replace');
      expect(find.byKey(const ValueKey('channel-host')), findsOneWidget);
      await enterKey(tester, 'channel-host', 'smtp2.example.com');
      await enterKey(tester, 'channel-port', '465');
      await enterKey(tester, 'channel-user', 'me');
      await enterKey(tester, 'channel-from', 'me@example.com');
      await enterKey(tester, 'channel-to', 'you@example.com');
      await enterKey(tester, 'channel-secret', 'new-Password-9');
      expect(
        tester
            .widget<TextField>(find.byKey(const ValueKey('channel-secret')))
            .obscureText,
        isTrue,
      );
      await tapKey(tester, 'channel-submit');
      expect(
        find.text('Replaces the saved destination for all profiles.'),
        findsOneWidget,
      );
      expect(find.text('Saves a new SMTP password.'), findsOneWidget);
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('channel-confirm-host')))
            .data,
        'New SMTP password for smtp2.example.com.',
      );
      expect(
        find.byKey(const ValueKey('channel-confirm-no-destinations')),
        findsOneWidget,
      );
      expectDialogHides(tester, ['new-Password-9']);
      await tapDialog(tester, 'channel-confirm');

      expect(posts, hasLength(2));
      expect(posts.last.body, {
        'action': 'update',
        'id': 'c-email',
        'revision': 'c' * 64,
        'confirm': true,
        'name': 'Work email',
        'secret': {'action': 'set', 'value': 'new-Password-9'},
        'config': {
          'host': 'smtp2.example.com',
          'port': 465,
          'user': 'me',
          'from': 'me@example.com',
          'to': 'you@example.com',
        },
      });
      expect(gets, hasLength(3));
      expect(
        find.text('Channel "Work email" updated for all profiles.'),
        findsOneWidget,
      );
      expectTextNotRendered(tester, 'new-Password-9');
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'webhook replacement keeps its generated secret, requires HTTPS, and shows only the host',
    (tester) async {
      var state = listState(
        channels: [
          channelJson(
            id: 'c-hook',
            name: 'Ops webhook',
            type: 'WEBHOOK',
            revision: 'b' * 64,
            deliveries: 2,
          ),
        ],
      );
      final gets = <http.Request>[];
      final posts = <({Json body, String key})>[];
      final client = channelClient(
        state: () => state,
        gets: gets,
        posts: posts,
        onPost: (body, key, call) async {
          state = applyPost(state, body, channelRevision: 'c' * 64);
          return http.Response('', 204);
        },
      );
      final fixture = await browserFixture(client);
      await pumpScreen(
        tester,
        fixture.api,
        fixture.device,
        size: const Size(320, 640),
      );

      await tapKey(tester, 'channel-edit-c-hook');
      expect(find.byKey(const ValueKey('channel-secret')), findsNothing);
      expect(find.byKey(const ValueKey('channel-clear-secret')), findsNothing);
      await tapKey(tester, 'channel-replace');
      expect(find.byKey(const ValueKey('channel-url')), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-secret')), findsNothing);

      for (final invalid in [
        'http://hooks.example.com/private-path?token=very-secret-token',
        'https://user:private@hooks.example.com/',
        'https://hooks.example.com:65536/',
        'https://hooks.example.com/#fragment',
      ]) {
        await enterKey(tester, 'channel-url', invalid);
        await tapKey(tester, 'channel-submit');
        expect(find.text('Enter an HTTPS webhook address.'), findsOneWidget);
        expect(posts, isEmpty);
      }

      const url =
          'https://hooks.example.com/private-path?token=very-secret-token';
      await enterKey(tester, 'channel-url', url);
      await tapKey(tester, 'channel-submit');
      expect(
        find.text('Replaces the saved destination for all profiles.'),
        findsOneWidget,
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('channel-confirm-host')))
            .data,
        'New destination host: hooks.example.com.',
      );
      expect(
        find.byKey(const ValueKey('channel-confirm-no-destinations')),
        findsOneWidget,
      );
      expectDialogHides(tester, [url, 'private-path', 'very-secret-token']);
      await tapDialog(tester, 'channel-confirm');

      expect(posts, hasLength(1));
      expect(posts.single.body, {
        'action': 'update',
        'id': 'c-hook',
        'revision': 'b' * 64,
        'confirm': true,
        'name': 'Ops webhook',
        'secret': {'action': 'keep'},
        'config': {'url': url},
      });
      expect(gets, hasLength(2));
      expect(
        find.text('Channel "Ops webhook" updated for all profiles.'),
        findsOneWidget,
      );
      expectTextNotRendered(tester, 'very-secret-token');
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'uncertain update retries the exact body and original key without reloading first',
    (tester) async {
      var state = listState(channels: [channelJson(deliveries: 4)]);
      final gets = <http.Request>[];
      final posts = <({Json body, String key})>[];
      final firstPost = Completer<http.Response>();
      final client = channelClient(
        state: () => state,
        gets: gets,
        posts: posts,
        onPost: (body, key, call) async {
          if (call == 1) return firstPost.future;
          state = applyPost(state, body, channelRevision: 'd' * 64);
          return http.Response('', 204);
        },
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device);
      expect(gets, hasLength(1));

      await tapKey(tester, 'channel-edit-c-email');
      await enterKey(tester, 'channel-name', 'Alerts renamed');
      await tapKey(tester, 'channel-submit');
      expect(
        find.text('Save changes to "Alerts renamed" for all profiles?'),
        findsOneWidget,
      );
      await tester.tap(find.byKey(const ValueKey('channel-confirm')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));

      expect(posts, hasLength(1));
      final body = posts.single.body;
      final key = posts.single.key;
      expect(body, {
        'action': 'update',
        'id': 'c-email',
        'revision': 'b' * 64,
        'confirm': true,
        'name': 'Alerts renamed',
        'secret': {'action': 'keep'},
      });
      expect(key, isNotEmpty);
      expect(find.byType(LinearProgressIndicator), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-form')), findsNothing);
      expect(
        tester
            .widget<FilledButton>(find.byKey(const ValueKey('channel-retry')))
            .onPressed,
        isNull,
      );
      expect(gets, hasLength(1));

      firstPost.complete(http.Response('', 503));
      await tester.pumpAndSettle();

      expect(posts, hasLength(1));
      expect(gets, hasLength(1));
      expect(
        find.text(
          'Change unconfirmed. Retry the same change or reopen this screen to check.',
        ),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('channel-reload')), findsNothing);
      final retry = find.byKey(const ValueKey('channel-retry'));
      expect(tester.widget<FilledButton>(retry).onPressed, isNotNull);
      await revealKey(tester, 'channel-edit-c-email');
      expect(
        tester
            .widget<OutlinedButton>(
              find.byKey(const ValueKey('channel-edit-c-email')),
            )
            .onPressed,
        isNull,
      );

      await tester.tap(retry);
      await tester.pumpAndSettle();

      expect(posts, hasLength(2));
      expect(posts.last.body, body);
      expect(posts.last.key, key);
      expect(gets, hasLength(2));
      expect(retry, findsNothing);
      expect(find.byKey(const ValueKey('channel-problem')), findsNothing);
      expect(
        find.text('Channel "Alerts renamed" updated for all profiles.'),
        findsOneWidget,
      );
      expect(find.text('Alerts renamed'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    '409 conflict requires reload, then a fresh revision and draft key',
    (tester) async {
      var state = listState(channels: [channelJson(deliveries: 4)]);
      final gets = <http.Request>[];
      final posts = <({Json body, String key})>[];
      final client = channelClient(
        state: () => state,
        gets: gets,
        posts: posts,
        onPost: (body, key, call) async {
          if (call == 1) {
            state = listState(
              revision: 'e' * 64,
              channels: [
                channelJson(
                  name: 'Changed elsewhere',
                  revision: 'e' * 64,
                  deliveries: 4,
                ),
              ],
            );
            return http.Response('', 409);
          }
          state = applyPost(state, body, channelRevision: 'f' * 64);
          return http.Response('', 204);
        },
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device);

      await tapKey(tester, 'channel-edit-c-email');
      await enterKey(tester, 'channel-name', 'My rename');
      await tapKey(tester, 'channel-submit');
      await tapDialog(tester, 'channel-confirm');

      expect(posts, hasLength(1));
      expect(posts.single.body['revision'], 'b' * 64);
      expect(posts.single.key, isNotEmpty);
      expect(gets, hasLength(1));
      expect(
        find.text(
          'Notification channels changed elsewhere. Reload before trying again.',
        ),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('channel-retry')), findsNothing);
      expect(find.byKey(const ValueKey('channel-reload')), findsOneWidget);
      await revealKey(tester, 'channel-edit-c-email');
      expect(
        tester
            .widget<OutlinedButton>(
              find.byKey(const ValueKey('channel-edit-c-email')),
            )
            .onPressed,
        isNull,
      );

      await tapKey(tester, 'channel-reload');
      expect(gets, hasLength(2));
      expect(find.byKey(const ValueKey('channel-problem')), findsNothing);
      expect(find.byKey(const ValueKey('channel-reload')), findsNothing);
      await revealKey(tester, 'channel-edit-c-email');
      expect(find.text('Changed elsewhere'), findsOneWidget);
      expect(
        tester
            .widget<OutlinedButton>(
              find.byKey(const ValueKey('channel-edit-c-email')),
            )
            .onPressed,
        isNotNull,
      );

      await tapKey(tester, 'channel-edit-c-email');
      await enterKey(tester, 'channel-name', 'My rename');
      await tapKey(tester, 'channel-submit');
      await tapDialog(tester, 'channel-confirm');

      expect(posts, hasLength(2));
      expect(posts.last.body, {
        'action': 'update',
        'id': 'c-email',
        'revision': 'e' * 64,
        'confirm': true,
        'name': 'My rename',
        'secret': {'action': 'keep'},
      });
      expect(posts.last.key, isNot(posts.first.key));
      expect(gets, hasLength(3));
      expect(
        find.text('Channel "My rename" updated for all profiles.'),
        findsOneWidget,
      );
      expect(find.text('My rename'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'delete confirms the delivery count, cancels, then deletes exactly',
    (tester) async {
      var state = listState(
        channels: [
          channelJson(
            id: 'c-hook',
            name: 'Ops webhook',
            type: 'WEBHOOK',
            revision: 'c' * 64,
            deliveries: 3,
          ),
        ],
      );
      final gets = <http.Request>[];
      final posts = <({Json body, String key})>[];
      final client = channelClient(
        state: () => state,
        gets: gets,
        posts: posts,
        onPost: (body, key, call) async {
          state = applyPost(
            state,
            body,
            channelRevision: 'd' * 64,
            listRevision: 'd' * 64,
          );
          return http.Response('', 204);
        },
      );
      final fixture = await browserFixture(client);
      await pumpScreen(
        tester,
        fixture.api,
        fixture.device,
        size: const Size(320, 640),
      );

      await tapKey(tester, 'channel-delete-c-hook');
      expect(
        find.text('Delete "Ops webhook" for all profiles?'),
        findsOneWidget,
      );
      expect(
        find.text(
          'Deletes the channel and 3 delivery records for all profiles.',
        ),
        findsOneWidget,
      );
      expect(find.text('Delete for all profiles'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('channel-confirm-legacy')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('channel-confirm-scope')),
        findsOneWidget,
      );
      expect(posts, isEmpty);

      await tapDialog(tester, 'channel-confirm-cancel');
      expect(posts, isEmpty);
      expect(find.byKey(const ValueKey('channel-c-hook')), findsOneWidget);
      expect(find.text('Ops webhook'), findsOneWidget);

      await tapKey(tester, 'channel-delete-c-hook');
      await tapDialog(tester, 'channel-confirm');

      expect(posts, hasLength(1));
      expect(posts.single.body, {
        'action': 'delete',
        'id': 'c-hook',
        'revision': 'c' * 64,
        'confirm': true,
      });
      expect(posts.single.key, isNotEmpty);
      expect(gets, hasLength(2));
      expect(find.byKey(const ValueKey('channel-c-hook')), findsNothing);
      expect(
        find.text('Channel "Ops webhook" deleted for all profiles.'),
        findsOneWidget,
      );
      expect(
        find.text('No notification channels are set up yet.'),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('channel-retry')), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('loading errors require reload and malformed lists are rejected', (
    tester,
  ) async {
    var mode = 'unavailable';
    var gets = 0;
    final client = MockClient((request) async {
      if (request.url.path == '/api/browser/v1/session') {
        return http.Response(jsonEncode({'id': scope}), 200);
      }
      expect(request.url.path, channelsPath);
      expect(request.method, 'GET');
      expect(request.headers['X-Vitae-Web-Session'], scope);
      gets += 1;
      return switch (mode) {
        'unavailable' => http.Response('', 503),
        'malformed' => http.Response(
          jsonEncode({
            'revision': 'a' * 64,
            'channels': [
              {...channelJson(), 'config': <String, dynamic>{}},
            ],
          }),
          200,
        ),
        'bad-active' => http.Response(
          jsonEncode({
            'revision': 'a' * 64,
            'channels': [channelJson(deliveries: 1, active: 2)],
          }),
          200,
        ),
        _ => http.Response(
          jsonEncode(listState(channels: [channelJson(deliveries: 1)])),
          200,
        ),
      };
    });
    final fixture = await browserFixture(client);
    await pumpScreen(tester, fixture.api, fixture.device);

    expect(
      find.text('Vitae is unavailable. Check the server and try again.'),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('channel-reload')), findsOneWidget);
    expect(find.byKey(const ValueKey('channel-retry')), findsNothing);

    mode = 'malformed';
    await tapKey(tester, 'channel-reload');
    expect(
      find.text(
        'Could not load notification channels. Check the connection and try again.',
      ),
      findsOneWidget,
    );
    expect(find.text('Work email'), findsNothing);
    expect(find.byKey(const ValueKey('channel-reload')), findsOneWidget);

    mode = 'bad-active';
    await tapKey(tester, 'channel-reload');
    expect(
      find.text(
        'Could not load notification channels. Check the connection and try again.',
      ),
      findsOneWidget,
    );
    expect(find.text('Work email'), findsNothing);

    mode = 'ok';
    await tapKey(tester, 'channel-reload');
    expect(gets, 4);
    expect(find.byKey(const ValueKey('channel-problem')), findsNothing);
    expect(find.byKey(const ValueKey('channel-reload')), findsNothing);
    expect(find.text('Work email'), findsOneWidget);
    expect(
      tester
          .widget<OutlinedButton>(
            find.byKey(const ValueKey('channel-edit-c-email')),
          )
          .onPressed,
      isNotNull,
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets('test sends are opt-in and gated while the form is open', (
    tester,
  ) async {
    final state = listState(
      channels: [
        channelJson(),
        channelJson(
          id: 'c-hook',
          name: 'Ops webhook',
          type: 'WEBHOOK',
          revision: 'c' * 64,
        ),
      ],
    );
    final gets = <http.Request>[];
    final tests = <({Json body, String key})>[];
    final client = testSendClient(
      state: () => state,
      gets: gets,
      tests: tests,
      onTest: (body, key, call) async =>
          http.Response(jsonEncode({'status': 'SENT'}), 200),
    );
    final fixture = await browserFixture(client);
    await pumpScreen(tester, fixture.api, fixture.device);

    expect(find.text('Send a test'), findsNothing);
    expect(find.byKey(const ValueKey('channel-test-c-email')), findsNothing);
    expect(find.byKey(const ValueKey('channel-test-c-hook')), findsNothing);

    await pumpScreen(tester, fixture.api, fixture.device, testSends: true);
    await expectTestButton(tester, 'c-email', enabled: true);
    await expectTestButton(tester, 'c-hook', enabled: true);

    await tapKey(tester, 'channel-add');
    expect(find.byKey(const ValueKey('channel-form')), findsOneWidget);
    await expectTestButton(tester, 'c-email', enabled: false);
    await expectTestButton(tester, 'c-hook', enabled: false);
    expect(tests, isEmpty);

    await tapKey(tester, 'channel-form-cancel');
    await expectTestButton(tester, 'c-email', enabled: true);
    await expectTestButton(tester, 'c-hook', enabled: true);
    expect(tests, isEmpty);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'test consent warns about real samples, paused names, saved destinations, and ntfy privacy',
    (tester) async {
      final state = listState(
        channels: [
          channelJson(deliveries: 3),
          channelJson(
            id: 'c-phone',
            name: 'Phone',
            type: 'NTFY',
            revision: 'c' * 64,
            hasSecret: false,
          ),
        ],
      );
      final gets = <http.Request>[];
      final tests = <({Json body, String key})>[];
      final client = testSendClient(
        state: () => state,
        gets: gets,
        tests: tests,
        onTest: (body, key, call) async =>
            http.Response(jsonEncode({'status': 'SENT'}), 200),
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device, testSends: true);

      await tapKey(tester, 'channel-test-c-email');
      expect(find.byType(AlertDialog), findsOneWidget);
      expect(find.text('Send a test to "Work email"?'), findsOneWidget);
      expect(
        find.text('This sends one real notification now.'),
        findsOneWidget,
      );
      expect(
        find.text(
          'The sample includes the channel name "Work email", even while the channel is paused.',
        ),
        findsOneWidget,
      );
      expect(
        find.text(
          'Check the saved destination before sending. Saved destination settings are not returned.',
        ),
        findsOneWidget,
      );
      expect(find.text('Send once'), findsOneWidget);
      expect(find.text('Cancel'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('channel-test-confirm')),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('channel-test-cancel')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('channel-confirm-legacy')),
        findsNothing,
      );
      expect(find.byKey(const ValueKey('channel-confirm-scope')), findsNothing);
      expect(
        find.byKey(const ValueKey('channel-test-ntfy-warning')),
        findsNothing,
      );
      expect(tests, isEmpty);
      expect(gets, hasLength(1));

      await tapDialog(tester, 'channel-test-cancel');
      expect(find.byType(AlertDialog), findsNothing);
      expect(tests, isEmpty);
      await expectTestButton(tester, 'c-email', enabled: true);

      await tapKey(tester, 'channel-test-c-phone');
      expect(find.text('Send a test to "Phone"?'), findsOneWidget);
      expect(find.text(publicWarning), findsOneWidget);
      expect(
        find.byKey(const ValueKey('channel-test-ntfy-warning')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('channel-confirm-legacy')),
        findsNothing,
      );
      expect(tests, isEmpty);

      await tapDialog(tester, 'channel-test-cancel');
      expect(tests, isEmpty);
      expect(gets, hasLength(1));
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'confirmed test sends the exact body once with a draft key, reloads, and reports SENT',
    (tester) async {
      final gets = <http.Request>[];
      final tests = <({Json body, String key})>[];
      final client = testSendClient(
        state: () => listState(
          channels: [channelJson(deliveries: gets.length == 1 ? 0 : 5)],
        ),
        gets: gets,
        tests: tests,
        onTest: (body, key, call) async =>
            http.Response(jsonEncode({'status': 'SENT'}), 200),
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device, testSends: true);
      expect(
        find.text('Email · 0 deliveries · No active deliveries'),
        findsOneWidget,
      );

      await tapKey(tester, 'channel-test-c-email');
      await tapDialog(tester, 'channel-test-confirm');

      expect(tests, hasLength(1));
      expect(tests.single.body, {
        'id': 'c-email',
        'revision': 'b' * 64,
        'confirm': true,
      });
      expect(tests.single.key, isNotEmpty);
      expect(gets, hasLength(2));
      expect(find.byKey(const ValueKey('channel-problem')), findsNothing);
      expect(find.byKey(const ValueKey('channel-retry')), findsNothing);
      expect(find.text('Test sample sent to "Work email".'), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-legacy-note')), findsOneWidget);
      await expectTestButton(tester, 'c-email', enabled: true);
      expect(
        find.text('Email · 5 deliveries · No active deliveries'),
        findsOneWidget,
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'failed test is reported and unknown is never resent automatically',
    (tester) async {
      final gets = <http.Request>[];
      final tests = <({Json body, String key})>[];
      final client = testSendClient(
        state: () => listState(
          channels: [channelJson(deliveries: gets.length == 1 ? 0 : 5)],
        ),
        gets: gets,
        tests: tests,
        onTest: (body, key, call) async => http.Response(
          jsonEncode({'status': call == 1 ? 'FAILED' : 'UNKNOWN'}),
          200,
        ),
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device, testSends: true);

      await tapKey(tester, 'channel-test-c-email');
      await tapDialog(tester, 'channel-test-confirm');

      expect(tests, hasLength(1));
      expect(gets, hasLength(2));
      expect(find.text(testFailed), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-problem')), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-notice')), findsNothing);
      expect(find.byKey(const ValueKey('channel-retry')), findsNothing);
      await expectTestButton(tester, 'c-email', enabled: true);
      expect(
        find.text('Email · 5 deliveries · No active deliveries'),
        findsOneWidget,
      );

      await tapKey(tester, 'channel-test-c-email');
      expect(find.text('Send a test to "Work email"?'), findsOneWidget);
      await tapDialog(tester, 'channel-test-confirm');

      expect(tests, hasLength(2));
      expect(tests.last.key, isNot(tests.first.key));
      expect(tests.last.body['revision'], 'b' * 64);
      expect(gets, hasLength(3));
      expect(find.text(testUnknown), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-problem')), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-notice')), findsNothing);
      expect(find.byKey(const ValueKey('channel-retry')), findsNothing);
      expect(find.byType(LinearProgressIndicator), findsNothing);

      await tester.pump(const Duration(seconds: 1));
      await tester.pumpAndSettle();
      expect(tests, hasLength(2));
      expect(gets, hasLength(3));

      await expectTestButton(tester, 'c-email', enabled: true);
      await tapKey(tester, 'channel-test-c-email');
      expect(find.byType(AlertDialog), findsOneWidget);
      await tapDialog(tester, 'channel-test-cancel');
      expect(tests, hasLength(2));
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'transient test error keeps pending and retries the exact body with the original key',
    (tester) async {
      final state = listState(channels: [channelJson()]);
      final gets = <http.Request>[];
      final tests = <({Json body, String key})>[];
      final client = testSendClient(
        state: () => state,
        gets: gets,
        tests: tests,
        onTest: (body, key, call) async => call == 1
            ? http.Response('', 503)
            : http.Response(jsonEncode({'status': 'SENT'}), 200),
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device, testSends: true);

      await tapKey(tester, 'channel-test-c-email');
      await tapDialog(tester, 'channel-test-confirm');

      expect(tests, hasLength(1));
      final body = tests.single.body;
      final key = tests.single.key;
      expect(body, {'id': 'c-email', 'revision': 'b' * 64, 'confirm': true});
      expect(gets, hasLength(1));
      expect(find.text(testUnconfirmed), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-problem')), findsOneWidget);
      expect(find.text('Retry same test'), findsOneWidget);
      expect(find.text(testRetryNote), findsOneWidget);
      final retry = find.byKey(const ValueKey('channel-retry'));
      expect(retry, findsOneWidget);
      expect(tester.widget<FilledButton>(retry).onPressed, isNotNull);
      await expectTestButton(tester, 'c-email', enabled: false);

      await tester.tap(retry);
      await tester.pumpAndSettle();

      expect(tests, hasLength(2));
      expect(tests.last.body, body);
      expect(tests.last.key, key);
      expect(gets, hasLength(2));
      expect(find.byKey(const ValueKey('channel-retry')), findsNothing);
      expect(find.byKey(const ValueKey('channel-problem')), findsNothing);
      expect(find.text(testRetryNote), findsNothing);
      expect(find.text('Test sample sent to "Work email".'), findsOneWidget);
      await expectTestButton(tester, 'c-email', enabled: true);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'test 409 requires reload for a stale revision or disallowed destination, then uses a fresh revision and key',
    (tester) async {
      var state = listState(channels: [channelJson()]);
      final gets = <http.Request>[];
      final tests = <({Json body, String key})>[];
      final client = testSendClient(
        state: () => state,
        gets: gets,
        tests: tests,
        onTest: (body, key, call) async {
          if (call == 1) {
            state = listState(
              revision: 'e' * 64,
              channels: [
                channelJson(name: 'Changed elsewhere', revision: 'e' * 64),
              ],
            );
            return http.Response('', 409);
          }
          return http.Response(jsonEncode({'status': 'SENT'}), 200);
        },
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device, testSends: true);

      await tapKey(tester, 'channel-test-c-email');
      await tapDialog(tester, 'channel-test-confirm');

      expect(tests, hasLength(1));
      expect(tests.single.body['revision'], 'b' * 64);
      expect(gets, hasLength(1));
      expect(find.text(testConflict), findsOneWidget);
      expect(find.byKey(const ValueKey('channel-retry')), findsNothing);
      expect(find.byKey(const ValueKey('channel-reload')), findsOneWidget);
      await expectTestButton(tester, 'c-email', enabled: false);

      await tapKey(tester, 'channel-reload');
      expect(gets, hasLength(2));
      expect(find.byKey(const ValueKey('channel-problem')), findsNothing);
      expect(find.byKey(const ValueKey('channel-reload')), findsNothing);
      await expectTestButton(tester, 'c-email', enabled: true);
      expect(find.text('Changed elsewhere'), findsOneWidget);

      await tapKey(tester, 'channel-test-c-email');
      await tapDialog(tester, 'channel-test-confirm');

      expect(tests, hasLength(2));
      expect(tests.last.body, {
        'id': 'c-email',
        'revision': 'e' * 64,
        'confirm': true,
      });
      expect(tests.last.key, isNot(tests.first.key));
      expect(gets, hasLength(3));
      expect(
        find.text('Test sample sent to "Changed elsewhere".'),
        findsOneWidget,
      );
      expect(tester.takeException(), isNull);
    },
  );
}
