import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/notification_preferences.dart';

const origin = 'https://vitae.example';
const scope = 'web_0123456789abcdef0123456789abcdef';
const preferencesPath = '/api/browser/v1/notification-preferences';

List<Json> eventCatalog() => [
  {
    'key': 'agent.run.finished',
    'label': 'Agent run finished',
    'hint': 'When a job agent run completes.',
  },
  {
    'key': 'application.sent',
    'label': 'Application sent',
    'hint': 'When an application email is accepted by Gmail.',
  },
];

Json channelState({
  required String id,
  required String name,
  required String type,
  required String revision,
  bool paused = false,
  int failures = 0,
  bool onlyNew = true,
  Map<String, bool> events = const {
    'agent.run.finished': true,
    'application.sent': false,
  },
}) => {
  'id': id,
  'name': name,
  'type': type,
  'revision': revision,
  'paused': paused,
  'failures': failures,
  'onlyNew': onlyNew,
  'events': events,
};

Json preferencesState({List<Json>? channels, List<Json>? events}) => {
  'channels':
      channels ??
      [
        channelState(
          id: 'chan-email',
          name: 'Work email',
          type: 'EMAIL',
          revision: 'a' * 64,
        ),
        channelState(
          id: 'chan-hook',
          name: 'Ops webhook',
          type: 'WEBHOOK',
          revision: 'b' * 64,
          paused: true,
          failures: 4,
          onlyNew: false,
          events: const {'agent.run.finished': false, 'application.sent': true},
        ),
      ],
  'events': events ?? eventCatalog(),
};

Json applyBody(Json state, Json body, String revision) {
  final id = body['id'] as String;
  final channels = (state['channels'] as List).cast<Json>();
  final next = <Json>[];
  for (final item in channels) {
    if (item['id'] != id) {
      next.add(item);
      continue;
    }
    final copy = <String, dynamic>{...item};
    copy['revision'] = revision;
    switch (body['action']) {
      case 'event':
        final events = Map<String, dynamic>.from(copy['events'] as Map);
        events[body['event'] as String] = body['on'] as bool;
        copy['events'] = events;
        break;
      case 'onlyNew':
        copy['onlyNew'] = body['onlyNew'] as bool;
        break;
      case 'resume':
        copy['paused'] = false;
        copy['failures'] = 0;
        break;
      default:
        throw StateError('Unexpected action ${body['action']}');
    }
    next.add(copy);
  }
  return {...state, 'channels': next};
}

Json stateWithFirstChannel(
  Map<String, dynamic> overrides, {
  Set<String> remove = const {},
}) {
  final state = preferencesState();
  final channels = (state['channels'] as List).cast<Json>();
  final first = <String, dynamic>{...channels.first, ...overrides};
  for (final key in remove) {
    first.remove(key);
  }
  return {
    ...state,
    'channels': [first, ...channels.skip(1)],
  };
}

Json withoutKey(Json state, String key) {
  final copy = <String, dynamic>{...state};
  copy.remove(key);
  return copy;
}

Future<({LiveApi api, Device device})> browserFixture(MockClient client) async {
  final api = LiveApi(origin, client: client);
  final device = await api.browserSession();
  return (api: api, device: device);
}

void expectPreferencesRequest(http.Request request) {
  expect(request.url.origin, origin);
  expect(request.url.path, preferencesPath);
  expect(request.url.query, isEmpty);
  expect(request.headers['X-Vitae-Web-Session'], scope);
  expect(request.headers.containsKey('Authorization'), isFalse);
}

MockClient preferencesClient(
  Future<http.Response> Function(http.Request request) handler,
) => MockClient((request) async {
  if (request.url.path == '/api/browser/v1/session') {
    return http.Response(jsonEncode({'id': scope}), 200);
  }
  expectPreferencesRequest(request);
  return handler(request);
});

Future<void> pumpScreen(
  WidgetTester tester,
  LiveApi api,
  Device device, {
  Size size = const Size(360, 760),
  Key? key,
  double textScale = 1,
  bool webhookKeys = false,
}) async {
  await tester.binding.setSurfaceSize(size);
  addTearDown(() => tester.binding.setSurfaceSize(null));
  await tester.pumpWidget(
    MaterialApp(
      builder: (context, child) => MediaQuery(
        data: MediaQuery.of(
          context,
        ).copyWith(textScaler: TextScaler.linear(textScale)),
        child: child!,
      ),
      home: NotificationPreferencesScreen(
        key: key,
        api: api,
        device: device,
        webhookKeys: webhookKeys,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

const webhookKeyPath = '/api/browser/v1/webhook-key';
const webhookRotatePath = '/api/browser/v1/webhook-key/rotate';

String signingKey(int seed) =>
    'whsec_${base64Url.encode(List.generate(32, (i) => (i + seed) & 0xff)).replaceAll('=', '')}';

MockClient webhookClient({
  required Json Function() state,
  required Future<http.Response> Function(Json body) onKey,
  required Future<http.Response> Function(http.Request request, Json body)
  onRotate,
  void Function()? onReload,
}) => MockClient((request) async {
  if (request.url.path == '/api/browser/v1/session') {
    return http.Response(jsonEncode({'id': scope}), 200);
  }
  expect(request.url.origin, origin);
  expect(request.url.query, isEmpty);
  expect(request.headers['X-Vitae-Web-Session'], scope);
  expect(request.headers.containsKey('Authorization'), isFalse);
  if (request.url.path == preferencesPath) {
    expect(request.method, 'GET');
    onReload?.call();
    return http.Response(jsonEncode(state()), 200);
  }
  expect(request.method, 'POST');
  expect(request.headers['content-type'], startsWith('application/json'));
  final body = jsonDecode(request.body) as Json;
  if (request.url.path == webhookKeyPath) return onKey(body);
  if (request.url.path == webhookRotatePath) {
    expect(request.headers['idempotency-key'], isNotEmpty);
    return onRotate(request, body);
  }
  throw StateError('Unexpected request ${request.method} ${request.url.path}');
});

List<String> syntheticClipboard(WidgetTester tester, {bool Function()? fail}) {
  final writes = <String>[];
  final messenger = tester.binding.defaultBinaryMessenger;
  messenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
    if (call.method == 'Clipboard.setData') {
      final args = (call.arguments as Map).cast<String, dynamic>();
      writes.add(args['text'] as String? ?? '');
      if (fail?.call() ?? false) {
        throw PlatformException(code: 'clipboard_unavailable');
      }
      return null;
    }
    return null;
  });
  addTearDown(
    () => messenger.setMockMethodCallHandler(SystemChannels.platform, null),
  );
  return writes;
}

void expectKeyNotRendered(WidgetTester tester, String key) {
  for (final text in tester.widgetList<Text>(find.byType(Text))) {
    final rendered = text.data ?? text.textSpan?.toPlainText() ?? '';
    expect(rendered, isNot(contains(key)));
  }
  expect(find.textContaining(key), findsNothing);
}

Future<void> scrollTo(WidgetTester tester, Finder finder) async {
  await tester.scrollUntilVisible(
    finder,
    200,
    scrollable: find.byType(Scrollable).first,
  );
  await tester.pumpAndSettle();
}

Future<void> tapOnScreen(WidgetTester tester, Finder finder) async {
  await scrollTo(tester, finder);
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

Future<void> scrollToTop(WidgetTester tester) async {
  await tester.drag(find.byType(Scrollable).first, const Offset(0, 3000));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets(
    'event and onlyNew toggles confirm, retry exactly, and reload after save',
    (tester) async {
      var state = preferencesState();
      final posts = <http.Request>[];
      final gets = <http.Request>[];
      final firstPost = Completer<http.Response>();
      final client = preferencesClient((r) async {
        if (r.method == 'GET') {
          gets.add(r);
          return http.Response(jsonEncode(state), 200);
        }
        posts.add(r);
        final body = jsonDecode(r.body) as Json;
        if (posts.length == 1) return firstPost.future;
        state = applyBody(state, body, posts.length == 2 ? 'c' * 64 : 'd' * 64);
        return http.Response('', 204);
      });
      final fixture = await browserFixture(client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device);

      expect(find.text('Notification preferences'), findsOneWidget);
      expect(
        find.text('Changes apply to all profiles and are saved one at a time.'),
        findsOneWidget,
      );
      expect(
        find.textContaining('Resuming delivery can send queued messages.'),
        findsOneWidget,
      );
      expect(find.text('Work email'), findsOneWidget);
      expect(find.text('Email · Active'), findsOneWidget);

      final eventTile = find.byKey(
        const ValueKey('notification-event-chan-email-application.sent'),
      );
      expect(tester.widget<SwitchListTile>(eventTile).value, isFalse);

      await tapOnScreen(tester, eventTile);
      expect(find.text('Turn on "Application sent"?'), findsOneWidget);
      expect(
        find.text('Subscribe "Work email" to "Application sent".'),
        findsOneWidget,
      );
      expect(find.text('This applies to all profiles.'), findsOneWidget);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(posts, isEmpty);
      expect(tester.widget<SwitchListTile>(eventTile).value, isFalse);

      await tapOnScreen(tester, eventTile);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));

      expect(posts, hasLength(1));
      final first = posts.single;
      expect(jsonDecode(first.body), {
        'id': 'chan-email',
        'revision': 'a' * 64,
        'confirm': true,
        'action': 'event',
        'event': 'application.sent',
        'on': true,
      });
      expect(first.headers['idempotency-key'], isNotEmpty);
      expect(find.byType(LinearProgressIndicator), findsOneWidget);
      expect(tester.widget<SwitchListTile>(eventTile).value, isFalse);
      expect(tester.widget<SwitchListTile>(eventTile).onChanged, isNull);

      firstPost.complete(http.Response('', 503));
      await tester.pumpAndSettle();

      expect(posts, hasLength(1));
      expect(gets, hasLength(1));
      expect(tester.widget<SwitchListTile>(eventTile).value, isFalse);
      expect(tester.widget<SwitchListTile>(eventTile).onChanged, isNull);
      expect(
        find.text(
          'Change unconfirmed. Retry the same change or reopen this screen to check.',
        ),
        findsOneWidget,
      );
      final retry = find.byKey(const ValueKey('notification-retry'));
      expect(retry, findsOneWidget);
      expect(find.text('Retry same change'), findsOneWidget);
      expect(tester.widget<FilledButton>(retry).onPressed, isNotNull);

      await tester.tap(retry);
      await tester.pumpAndSettle();

      expect(posts, hasLength(2));
      expect(posts.last.body, first.body);
      expect(
        posts.last.headers['idempotency-key'],
        first.headers['idempotency-key'],
      );
      expect(gets, hasLength(2));
      expect(retry, findsNothing);
      expect(
        find.text(
          'Saved for all profiles: "Application sent" is on for "Work email".',
        ),
        findsOneWidget,
      );
      expect(tester.widget<SwitchListTile>(eventTile).value, isTrue);
      expect(tester.widget<SwitchListTile>(eventTile).onChanged, isNotNull);

      final onlyNewTile = find.byKey(
        const ValueKey('notification-onlyNew-chan-email'),
      );
      await scrollTo(tester, onlyNewTile);
      expect(tester.widget<SwitchListTile>(onlyNewTile).value, isTrue);
      await tapOnScreen(tester, onlyNewTile);
      expect(find.text('Send every run?'), findsOneWidget);
      expect(
        find.text(
          'Include runs without new postings or failures in agent run alerts for "Work email".',
        ),
        findsOneWidget,
      );
      expect(find.text('Turn off for all profiles'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();

      expect(posts, hasLength(3));
      expect(jsonDecode(posts.last.body), {
        'id': 'chan-email',
        'revision': 'c' * 64,
        'confirm': true,
        'action': 'onlyNew',
        'onlyNew': false,
      });
      expect(
        posts.last.headers['idempotency-key'],
        isNot(first.headers['idempotency-key']),
      );
      expect(gets, hasLength(3));
      expect(tester.widget<SwitchListTile>(onlyNewTile).value, isFalse);
      expect(
        find.text(
          'Agent run filter disabled for "Work email" across all profiles.',
        ),
        findsOneWidget,
      );

      await tapOnScreen(tester, onlyNewTile);
      expect(find.text('Only send something new?'), findsOneWidget);
      expect(
        find.text(
          'Skip agent run alerts for "Work email" if there are no new postings or failures.',
        ),
        findsOneWidget,
      );
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(posts, hasLength(3));
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('resuming a paused channel warns and saves for all profiles', (
    tester,
  ) async {
    var state = preferencesState();
    final posts = <http.Request>[];
    final gets = <http.Request>[];
    final client = preferencesClient((r) async {
      if (r.method == 'GET') {
        gets.add(r);
        return http.Response(jsonEncode(state), 200);
      }
      posts.add(r);
      final body = jsonDecode(r.body) as Json;
      state = applyBody(state, body, 'e' * 64);
      return http.Response('', 204);
    });
    final fixture = await browserFixture(client);
    addTearDown(fixture.api.close);
    await pumpScreen(
      tester,
      fixture.api,
      fixture.device,
      size: const Size(320, 640),
    );

    expect(find.text('Work email'), findsOneWidget);
    expect(find.text('Email · Active'), findsOneWidget);

    final resume = find.byKey(const ValueKey('notification-resume-chan-hook'));
    await scrollTo(tester, resume);
    expect(find.text('Webhook · Paused'), findsOneWidget);
    expect(
      find.text('Paused after 4 failed deliveries in a row.'),
      findsOneWidget,
    );

    await tapOnScreen(tester, resume);
    expect(find.text('Resume "Ops webhook"?'), findsOneWidget);
    expect(
      find.text(
        'Resuming "Ops webhook" resets its failure count to zero and may allow queued deliveries to be sent.',
      ),
      findsOneWidget,
    );
    expect(find.text('Failed deliveries in a row: 4.'), findsOneWidget);
    expect(find.text('This applies to all profiles.'), findsOneWidget);
    expect(find.text('Resume for all profiles'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(posts, isEmpty);
    expect(resume, findsOneWidget);

    await tapOnScreen(tester, resume);
    await tester.tap(find.byKey(const ValueKey('notification-confirm')));
    await tester.pumpAndSettle();

    expect(posts, hasLength(1));
    expect(jsonDecode(posts.single.body), {
      'id': 'chan-hook',
      'revision': 'b' * 64,
      'confirm': true,
      'action': 'resume',
    });
    expect(posts.single.headers['idempotency-key'], isNotEmpty);
    expect(gets, hasLength(2));
    await scrollToTop(tester);
    expect(
      find.text(
        'Resumed "Ops webhook" for all profiles. Failures reset to zero.',
      ),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('notification-retry')), findsNothing);
    final channels = (state['channels'] as List).cast<Json>();
    final resumed = channels.firstWhere((item) => item['id'] == 'chan-hook');
    expect(resumed['paused'], isFalse);
    expect(resumed['failures'], 0);
    expect(resumed['revision'], 'e' * 64);

    await scrollTo(tester, find.text('Webhook · Active'));
    expect(find.text('Webhook · Paused'), findsNothing);
    expect(
      find.byKey(const ValueKey('notification-resume-chan-hook')),
      findsNothing,
    );
    expect(
      find.text('Paused after 4 failed deliveries in a row.'),
      findsNothing,
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'conflicts require reload before resending with fresh revision and key',
    (tester) async {
      var state = preferencesState();
      final posts = <http.Request>[];
      final gets = <http.Request>[];
      final client = preferencesClient((r) async {
        if (r.method == 'GET') {
          gets.add(r);
          return http.Response(jsonEncode(state), 200);
        }
        posts.add(r);
        final body = jsonDecode(r.body) as Json;
        if (posts.length == 1) {
          final channels = (state['channels'] as List).cast<Json>();
          state = {
            ...state,
            'channels': [
              for (final item in channels)
                if (item['id'] == 'chan-email')
                  {...item, 'revision': 'f' * 64, 'onlyNew': false}
                else
                  item,
            ],
          };
          return http.Response('', 409);
        }
        state = applyBody(state, body, '1' * 64);
        return http.Response('', 204);
      });
      final fixture = await browserFixture(client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device);

      final eventTile = find.byKey(
        const ValueKey('notification-event-chan-email-application.sent'),
      );
      await tapOnScreen(tester, eventTile);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();

      expect(posts, hasLength(1));
      expect(jsonDecode(posts.single.body), {
        'id': 'chan-email',
        'revision': 'a' * 64,
        'confirm': true,
        'action': 'event',
        'event': 'application.sent',
        'on': true,
      });
      expect(
        find.text(
          'Notification preferences changed elsewhere. Reload to review them.',
        ),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('notification-retry')), findsNothing);
      expect(tester.widget<SwitchListTile>(eventTile).onChanged, isNull);
      expect(tester.widget<SwitchListTile>(eventTile).value, isFalse);
      expect(gets, hasLength(1));

      final reload = find.byKey(const ValueKey('notification-reload'));
      await scrollTo(tester, reload);
      expect(reload, findsOneWidget);
      expect(gets, hasLength(1));

      await tapOnScreen(tester, reload);
      expect(gets, hasLength(2));
      expect(reload, findsNothing);

      await scrollToTop(tester);
      expect(
        find.text(
          'Notification preferences changed elsewhere. Reload to review them.',
        ),
        findsNothing,
      );
      final onlyNewTile = find.byKey(
        const ValueKey('notification-onlyNew-chan-email'),
      );
      await scrollTo(tester, onlyNewTile);
      expect(tester.widget<SwitchListTile>(onlyNewTile).value, isFalse);
      expect(tester.widget<SwitchListTile>(eventTile).value, isFalse);
      expect(tester.widget<SwitchListTile>(eventTile).onChanged, isNotNull);

      await tapOnScreen(tester, eventTile);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();

      expect(posts, hasLength(2));
      expect(jsonDecode(posts.last.body), {
        'id': 'chan-email',
        'revision': 'f' * 64,
        'confirm': true,
        'action': 'event',
        'event': 'application.sent',
        'on': true,
      });
      expect(
        posts.last.headers['idempotency-key'],
        isNot(posts.first.headers['idempotency-key']),
      );
      expect(gets, hasLength(3));
      expect(
        find.text(
          'Saved for all profiles: "Application sent" is on for "Work email".',
        ),
        findsOneWidget,
      );
      expect(tester.widget<SwitchListTile>(eventTile).value, isTrue);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('loading errors show safe messages and recover on reload', (
    tester,
  ) async {
    var mode = 'unavailable';
    final client = preferencesClient((r) async {
      return switch (mode) {
        'unavailable' => http.Response('', 503),
        'malformed' => http.Response(
          jsonEncode({
            'channels': <Json>[],
            'events': [
              {'key': 'bad key', 'label': '', 'hint': 7},
            ],
          }),
          200,
        ),
        _ => http.Response(jsonEncode(preferencesState()), 200),
      };
    });
    final fixture = await browserFixture(client);
    addTearDown(fixture.api.close);
    await pumpScreen(tester, fixture.api, fixture.device);

    expect(find.text('Notification preferences'), findsOneWidget);
    expect(
      find.text('Vitae is unavailable. Check the server and try again.'),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('notification-reload')), findsOneWidget);
    expect(find.byKey(const ValueKey('notification-retry')), findsNothing);

    mode = 'malformed';
    await tapOnScreen(
      tester,
      find.byKey(const ValueKey('notification-reload')),
    );
    expect(
      find.text(
        'Could not load notification preferences. Check the connection and try again.',
      ),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('notification-reload')), findsOneWidget);
    expect(
      find.text('Vitae is unavailable. Check the server and try again.'),
      findsNothing,
    );

    mode = 'ok';
    await tapOnScreen(
      tester,
      find.byKey(const ValueKey('notification-reload')),
    );
    expect(
      find.text(
        'Could not load notification preferences. Check the connection and try again.',
      ),
      findsNothing,
    );
    expect(find.byKey(const ValueKey('notification-reload')), findsNothing);
    expect(
      find.text('Changes apply to all profiles and are saved one at a time.'),
      findsOneWidget,
    );
    expect(find.text('Work email'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('rejected saves show the server message and require a reload', (
    tester,
  ) async {
    var state = preferencesState();
    final posts = <http.Request>[];
    final client = preferencesClient((r) async {
      if (r.method == 'GET') {
        return http.Response(jsonEncode(state), 200);
      }
      posts.add(r);
      final body = jsonDecode(r.body) as Json;
      if (posts.length == 1) return http.Response('', 400);
      state = applyBody(state, body, 'c' * 64);
      return http.Response('', 204);
    });
    final fixture = await browserFixture(client);
    addTearDown(fixture.api.close);
    await pumpScreen(tester, fixture.api, fixture.device);

    final eventTile = find.byKey(
      const ValueKey('notification-event-chan-email-application.sent'),
    );
    await tapOnScreen(tester, eventTile);
    await tester.tap(find.byKey(const ValueKey('notification-confirm')));
    await tester.pumpAndSettle();

    expect(posts, hasLength(1));
    expect(find.text('Check the information you entered.'), findsOneWidget);
    expect(find.byKey(const ValueKey('notification-retry')), findsNothing);
    expect(tester.widget<SwitchListTile>(eventTile).onChanged, isNull);
    expect(tester.widget<SwitchListTile>(eventTile).value, isFalse);

    await tester.tap(find.byKey(const ValueKey('notification-refresh')));
    await tester.pumpAndSettle();
    expect(find.text('Check the information you entered.'), findsNothing);
    expect(find.byKey(const ValueKey('notification-reload')), findsNothing);
    expect(tester.widget<SwitchListTile>(eventTile).onChanged, isNotNull);

    await tapOnScreen(tester, eventTile);
    await tester.tap(find.byKey(const ValueKey('notification-confirm')));
    await tester.pumpAndSettle();
    expect(posts, hasLength(2));
    expect(
      posts.last.headers['idempotency-key'],
      isNot(posts.first.headers['idempotency-key']),
    );
    expect(tester.widget<SwitchListTile>(eventTile).value, isTrue);
    expect(tester.takeException(), isNull);
  });

  testWidgets('malformed responses are rejected without partial rendering', (
    tester,
  ) async {
    final base = preferencesState();
    final baseChannels = (base['channels'] as List).cast<Json>();
    final baseEvents = (base['events'] as List).cast<Json>();
    final variants = <String, Json>{
      'extra top-level field': {...base, 'revision': 'a' * 64},
      'missing events': withoutKey(base, 'events'),
      'channels not a list': {...base, 'channels': 'none'},
      'events not a list': {...base, 'events': <String, dynamic>{}},
      'bad channel revision': stateWithFirstChannel({'revision': 'abc'}),
      'uppercase channel revision': stateWithFirstChannel({
        'revision': 'A' * 64,
      }),
      'negative failures': stateWithFirstChannel({'failures': -1}),
      'non-integer failures': stateWithFirstChannel({'failures': '0'}),
      'non-boolean paused': stateWithFirstChannel({'paused': 1}),
      'non-boolean onlyNew': stateWithFirstChannel({'onlyNew': 'true'}),
      'missing onlyNew': stateWithFirstChannel(
        const {},
        remove: const {'onlyNew'},
      ),
      'extra channel field': stateWithFirstChannel({
        'config': <String, dynamic>{},
      }),
      'blank channel name': stateWithFirstChannel({'name': '   '}),
      'control character in channel name': stateWithFirstChannel({
        'name': 'Work\nemail',
      }),
      'events not a map': stateWithFirstChannel({
        'events': ['agent.run.finished', 'application.sent'],
      }),
      'missing event value': stateWithFirstChannel({
        'events': {'agent.run.finished': true},
      }),
      'event value not boolean': stateWithFirstChannel({
        'events': {'agent.run.finished': true, 'application.sent': 1},
      }),
      'unknown event key': stateWithFirstChannel({
        'events': {'agent.run.finished': true, 'other.event': false},
      }),
      'duplicate channel id': {
        ...base,
        'channels': [
          baseChannels.first,
          {...baseChannels.last, 'id': 'chan-email'},
        ],
      },
      'blank event label': {
        ...base,
        'events': [
          {...baseEvents.first, 'label': ''},
          baseEvents.last,
        ],
      },
      'duplicate event key': {
        ...base,
        'events': [
          baseEvents.first,
          {...baseEvents.last, 'key': baseEvents.first['key']},
        ],
      },
      'non-string event hint': {
        ...base,
        'events': [
          {...baseEvents.first, 'hint': 4},
          baseEvents.last,
        ],
      },
      'missing event hint': {
        ...base,
        'events': [withoutKey(baseEvents.first, 'hint'), baseEvents.last],
      },
    };

    for (final entry in variants.entries) {
      final client = preferencesClient(
        (r) async => http.Response(jsonEncode(entry.value), 200),
      );
      final fixture = await browserFixture(client);
      await pumpScreen(tester, fixture.api, fixture.device, key: UniqueKey());
      expect(
        find.text(
          'Could not load notification preferences. Check the connection and try again.',
        ),
        findsOneWidget,
        reason: entry.key,
      );
      expect(
        find.byKey(const ValueKey('notification-reload')),
        findsOneWidget,
        reason: entry.key,
      );
      expect(
        find.byKey(const ValueKey('notification-retry')),
        findsNothing,
        reason: entry.key,
      );
      expect(find.text('Work email'), findsNothing, reason: entry.key);
      fixture.api.close();
    }
    expect(tester.takeException(), isNull);
  });

  testWidgets('notification preferences refuse non-browser devices', (
    tester,
  ) async {
    var requests = 0;
    final client = MockClient((r) async {
      requests += 1;
      return http.Response('', 500);
    });
    final api = LiveApi(origin, client: client);
    addTearDown(api.close);
    final device = Device(Uri.parse(origin), 'device-token');
    await pumpScreen(tester, api, device);

    expect(requests, 0);
    expect(find.text('Notification preferences'), findsOneWidget);
    expect(
      find.text(
        'Notification preferences are available only in the signed-in web app.',
      ),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('notification-reload')), findsNothing);
    expect(find.byKey(const ValueKey('notification-retry')), findsNothing);
    expect(find.byTooltip('Reload notification preferences'), findsOneWidget);
    expect(
      tester
          .widget<IconButton>(
            find.byKey(const ValueKey('notification-refresh')),
          )
          .onPressed,
      isNull,
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets('long content stays usable on a compact narrow screen', (
    tester,
  ) async {
    const longEventKey = 'job.agent.run.finished.with.details';
    const longChannelName =
        'Work email for application updates and interview reminders';
    Json longState() => {
      'channels': [
        channelState(
          id: 'chan-long',
          name: longChannelName,
          type: 'WEBHOOK',
          revision: 'a' * 64,
          paused: true,
          failures: 12,
          onlyNew: true,
          events: const {longEventKey: false},
        ),
      ],
      'events': [
        {
          'key': longEventKey,
          'label': 'Job agent run finished with a very long descriptive label',
          'hint':
              'Sent when a job agent run completes and includes a long explanation about what happened.',
        },
      ],
    };

    var state = longState();
    final posts = <http.Request>[];
    final client = preferencesClient((r) async {
      if (r.method == 'GET') {
        return http.Response(jsonEncode(state), 200);
      }
      posts.add(r);
      final body = jsonDecode(r.body) as Json;
      state = applyBody(state, body, 'b' * 64);
      return http.Response('', 204);
    });
    final fixture = await browserFixture(client);
    addTearDown(fixture.api.close);
    await pumpScreen(
      tester,
      fixture.api,
      fixture.device,
      size: const Size(320, 640),
      textScale: 1.15,
    );

    expect(find.text(longChannelName), findsOneWidget);
    expect(find.text('Webhook · Paused'), findsOneWidget);
    expect(
      find.text('Paused after 12 failed deliveries in a row.'),
      findsOneWidget,
    );
    expect(tester.takeException(), isNull);

    final eventTile = find.byKey(
      const ValueKey('notification-event-chan-long-$longEventKey'),
    );
    await scrollTo(tester, eventTile);
    await tapOnScreen(tester, eventTile);
    expect(
      find.text(
        'Turn on "Job agent run finished with a very long descriptive label"?',
      ),
      findsOneWidget,
    );
    expect(
      find.text(
        'Subscribe "$longChannelName" to "Job agent run finished with a very long descriptive label".',
      ),
      findsOneWidget,
    );
    expect(find.text('This applies to all profiles.'), findsOneWidget);
    expect(tester.takeException(), isNull);

    await tester.tap(find.byKey(const ValueKey('notification-confirm')));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    expect(posts, hasLength(1));
    final channels = (state['channels'] as List).cast<Json>();
    expect((channels.first['events'] as Map)[longEventKey], isTrue);

    await scrollTo(tester, eventTile);
    expect(tester.widget<SwitchListTile>(eventTile).value, isTrue);
    expect(tester.takeException(), isNull);
  });

  testWidgets('empty channels state stays usable on a narrow screen', (
    tester,
  ) async {
    final client = preferencesClient(
      (r) async =>
          http.Response(jsonEncode(preferencesState(channels: [])), 200),
    );
    final fixture = await browserFixture(client);
    addTearDown(fixture.api.close);
    await pumpScreen(
      tester,
      fixture.api,
      fixture.device,
      size: const Size(320, 560),
    );

    expect(
      find.text('No notification channels are set up yet.'),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('notification-legacy-note')),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('notification-retry')), findsNothing);
    expect(find.byKey(const ValueKey('notification-reload')), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'webhook signing key actions require the opt-in and a webhook channel',
    (tester) async {
      final keyRequests = <Json>[];
      final client = webhookClient(
        state: preferencesState,
        onKey: (body) async {
          keyRequests.add(body);
          return http.Response(jsonEncode({'secret': signingKey(1)}), 200);
        },
        onRotate: (request, body) async => http.Response('', 204),
      );
      final fixture = await browserFixture(client);
      addTearDown(fixture.api.close);

      await pumpScreen(tester, fixture.api, fixture.device);
      final hookCard = find.byKey(
        const ValueKey('notification-channel-chan-hook'),
      );
      await scrollTo(tester, hookCard);
      expect(find.text('Ops webhook'), findsOneWidget);
      expect(find.text('Copy signing key'), findsNothing);
      expect(find.text('Rotate signing key'), findsNothing);
      expect(
        find.byKey(const ValueKey('notification-webhook-copy-chan-hook')),
        findsNothing,
      );

      await pumpScreen(
        tester,
        fixture.api,
        fixture.device,
        webhookKeys: true,
        key: UniqueKey(),
      );
      final copy = find.byKey(
        const ValueKey('notification-webhook-copy-chan-hook'),
      );
      final rotate = find.byKey(
        const ValueKey('notification-webhook-rotate-chan-hook'),
      );
      await scrollTo(tester, copy);
      expect(copy, findsOneWidget);
      expect(rotate, findsOneWidget);
      expect(find.text('Copy signing key'), findsOneWidget);
      expect(find.text('Rotate signing key'), findsOneWidget);
      await scrollToTop(tester);
      final emailCard = find.byKey(
        const ValueKey('notification-channel-chan-email'),
      );
      await scrollTo(tester, emailCard);
      expect(
        find.descendant(of: emailCard, matching: find.text('Copy signing key')),
        findsNothing,
      );
      expect(
        find.descendant(
          of: emailCard,
          matching: find.text('Rotate signing key'),
        ),
        findsNothing,
      );
      expect(keyRequests, isEmpty);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'copy signing key confirms, fetches, and copies only on the explicit button',
    (tester) async {
      final key = signingKey(1);
      final keyBodies = <Json>[];
      var clipboardFails = false;
      final writes = syntheticClipboard(tester, fail: () => clipboardFails);
      final client = webhookClient(
        state: preferencesState,
        onKey: (body) async {
          keyBodies.add(body);
          return http.Response(jsonEncode({'secret': key}), 200);
        },
        onRotate: (request, body) async => http.Response('', 204),
      );
      final fixture = await browserFixture(client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device, webhookKeys: true);

      final copy = find.byKey(
        const ValueKey('notification-webhook-copy-chan-hook'),
      );
      await scrollTo(tester, copy);
      await tapOnScreen(tester, copy);
      expect(find.text('Copy signing key for "Ops webhook"?'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('notification-clipboard-privacy')),
        findsOneWidget,
      );
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(keyBodies, isEmpty);
      expect(writes, isEmpty);

      await tapOnScreen(tester, copy);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();
      expect(keyBodies, [
        {'id': 'chan-hook', 'revision': 'b' * 64, 'confirm': true},
      ]);
      expect(writes, isEmpty);
      expect(
        find.byKey(const ValueKey('notification-copy-to-clipboard')),
        findsOneWidget,
      );
      expect(find.text('Copy to clipboard'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('notification-copy-privacy')),
        findsOneWidget,
      );
      expectKeyNotRendered(tester, key);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(writes, isEmpty);
      expect(find.textContaining('copied to clipboard'), findsNothing);

      await tapOnScreen(tester, copy);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();
      expect(keyBodies, hasLength(2));
      expect(writes, isEmpty);
      await tester.tap(
        find.byKey(const ValueKey('notification-copy-to-clipboard')),
      );
      await tester.pumpAndSettle();
      expect(writes, [key]);
      expect(
        find.byKey(const ValueKey('notification-copy-to-clipboard')),
        findsNothing,
      );
      expectKeyNotRendered(tester, key);
      await scrollToTop(tester);
      expect(
        find.textContaining(
          'Signing key for "Ops webhook" copied to clipboard.',
        ),
        findsOneWidget,
      );

      clipboardFails = true;
      await tapOnScreen(tester, copy);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();
      await tester.tap(
        find.byKey(const ValueKey('notification-copy-to-clipboard')),
      );
      await tester.pumpAndSettle();
      expect(writes, [key, key]);
      expect(
        find.text(
          'Could not confirm the clipboard update. Check clipboard permissions and try again.',
        ),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('notification-copy-to-clipboard')),
        findsOneWidget,
      );
      expect(find.textContaining('copied to clipboard'), findsNothing);
      expectKeyNotRendered(tester, key);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('notification-copy-to-clipboard')),
        findsNothing,
      );
      expect(find.textContaining('copied to clipboard'), findsNothing);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'rotating a webhook key retries exactly, reloads, then copies only after explicit confirm',
    (tester) async {
      var state = preferencesState();
      final oldRevision = 'b' * 64;
      final newRevision = 'c' * 64;
      final newKey = signingKey(2);
      final firstRotate = Completer<http.Response>();
      final rotateRequests = <({Json body, String key})>[];
      final keyBodies = <Json>[];
      var gets = 0;
      final writes = syntheticClipboard(tester);
      final client = webhookClient(
        state: () => state,
        onKey: (body) async {
          keyBodies.add(body);
          return http.Response(jsonEncode({'secret': newKey}), 200);
        },
        onRotate: (request, body) async {
          rotateRequests.add((
            body: body,
            key: request.headers['idempotency-key']!,
          ));
          if (rotateRequests.length == 1) return firstRotate.future;
          final channels = (state['channels'] as List).cast<Json>();
          state = {
            ...state,
            'channels': [
              for (final item in channels)
                if (item['id'] == 'chan-hook')
                  {...item, 'revision': newRevision}
                else
                  item,
            ],
          };
          return http.Response('', 204);
        },
        onReload: () => gets += 1,
      );
      final fixture = await browserFixture(client);
      addTearDown(fixture.api.close);
      // Keep both the progress bar and second channel mounted during the write.
      await pumpScreen(
        tester,
        fixture.api,
        fixture.device,
        webhookKeys: true,
        size: const Size(800, 1800),
      );
      expect(gets, 1);

      final rotate = find.byKey(
        const ValueKey('notification-webhook-rotate-chan-hook'),
      );
      await tapOnScreen(tester, rotate);
      expect(
        find.text('Rotate signing key for "Ops webhook"?'),
        findsOneWidget,
      );
      expect(
        find.text(
          'The old signing key for "Ops webhook" becomes invalid immediately.',
        ),
        findsOneWidget,
      );
      expect(
        find.text('Update your webhook receiver with the new key.'),
        findsOneWidget,
      );
      expect(find.text('Queued messages may use the new key.'), findsOneWidget);
      expect(find.text('This applies to all profiles.'), findsOneWidget);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(rotateRequests, isEmpty);
      expect(gets, 1);

      await tapOnScreen(tester, rotate);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));
      expect(rotateRequests, hasLength(1));
      expect(rotateRequests.single.body, {
        'id': 'chan-hook',
        'revision': oldRevision,
        'confirm': true,
      });
      expect(rotateRequests.single.key, isNotEmpty);
      expect(find.byType(LinearProgressIndicator), findsOneWidget);
      expect(tester.widget<OutlinedButton>(rotate).onPressed, isNull);
      expect(keyBodies, isEmpty);
      expect(writes, isEmpty);

      firstRotate.complete(http.Response('', 503));
      await tester.pumpAndSettle();
      expect(gets, 1);
      expect(
        find.text(
          'Change unconfirmed. Retry the same change or reopen this screen to check.',
        ),
        findsOneWidget,
      );
      final retry = find.byKey(const ValueKey('notification-retry'));
      expect(tester.widget<FilledButton>(retry).onPressed, isNotNull);
      await tester.tap(retry);
      await tester.pumpAndSettle();

      expect(rotateRequests, hasLength(2));
      expect(rotateRequests.last.body, rotateRequests.first.body);
      expect(rotateRequests.last.key, rotateRequests.first.key);
      expect(gets, 2);
      expect(retry, findsNothing);
      expect(keyBodies, isEmpty);
      expect(writes, isEmpty);
      expectKeyNotRendered(tester, newKey);
      expect(
        find.textContaining(
          'Signing key rotated for "Ops webhook" across all profiles.',
        ),
        findsOneWidget,
      );

      final copy = find.byKey(
        const ValueKey('notification-webhook-copy-chan-hook'),
      );
      await tapOnScreen(tester, copy);
      expect(find.text('Copy signing key for "Ops webhook"?'), findsOneWidget);
      expect(keyBodies, isEmpty);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();
      expect(keyBodies, [
        {'id': 'chan-hook', 'revision': newRevision, 'confirm': true},
      ]);
      expect(writes, isEmpty);
      expectKeyNotRendered(tester, newKey);
      await tester.tap(
        find.byKey(const ValueKey('notification-copy-to-clipboard')),
      );
      await tester.pumpAndSettle();
      expect(writes, [newKey]);
      await scrollToTop(tester);
      expect(
        find.textContaining(
          'Signing key for "Ops webhook" copied to clipboard.',
        ),
        findsOneWidget,
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('signing key fetch conflicts, revocations, and failures stay safe', (
    tester,
  ) async {
    final writes = syntheticClipboard(tester);
    final cases =
        <
          ({
            String name,
            Future<http.Response> Function() reply,
            String message,
            bool stale,
            String? forbidden,
          })
        >[
          (
            name: 'conflict',
            reply: () async => http.Response('', 409),
            message:
                'The webhook changed or its key is unreadable. Reload and check the server secret before rotating.',
            stale: true,
            forbidden: null,
          ),
          (
            name: 'revoked',
            reply: () async => http.Response('', 401),
            message: 'Your session ended. Sign in again.',
            stale: true,
            forbidden: null,
          ),
          (
            name: 'malformed',
            reply: () async =>
                http.Response(jsonEncode({'secret': 'whsec_short'}), 200),
            message:
                'Could not retrieve the signing key. Check the connection and try again.',
            stale: false,
            forbidden: 'whsec_short',
          ),
          (
            name: 'unavailable',
            reply: () async => http.Response('', 503),
            message:
                'Could not retrieve the signing key. Check the connection and try again.',
            stale: false,
            forbidden: null,
          ),
        ];
    for (final item in cases) {
      final client = webhookClient(
        state: preferencesState,
        onKey: (body) async => item.reply(),
        onRotate: (request, body) async => http.Response('', 204),
      );
      final fixture = await browserFixture(client);
      await pumpScreen(
        tester,
        fixture.api,
        fixture.device,
        webhookKeys: true,
        key: UniqueKey(),
      );
      final copy = find.byKey(
        const ValueKey('notification-webhook-copy-chan-hook'),
      );
      await tapOnScreen(tester, copy);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();
      expect(find.text(item.message), findsOneWidget, reason: item.name);
      expect(
        find.byKey(const ValueKey('notification-copy-to-clipboard')),
        findsNothing,
        reason: item.name,
      );
      expect(
        find.byKey(const ValueKey('notification-retry')),
        findsNothing,
        reason: item.name,
      );
      expect(writes, isEmpty, reason: item.name);
      if (item.forbidden != null) {
        expect(
          find.textContaining(item.forbidden!),
          findsNothing,
          reason: item.name,
        );
      } else {
        expectKeyNotRendered(tester, signingKey(1));
      }
      if (item.stale) {
        expect(
          find.byKey(const ValueKey('notification-reload')),
          findsOneWidget,
          reason: item.name,
        );
        await scrollTo(tester, copy);
        expect(
          tester.widget<OutlinedButton>(copy).onPressed,
          isNull,
          reason: item.name,
        );
      } else {
        expect(
          find.byKey(const ValueKey('notification-reload')),
          findsNothing,
          reason: item.name,
        );
        await scrollTo(tester, copy);
        expect(
          tester.widget<OutlinedButton>(copy).onPressed,
          isNotNull,
          reason: item.name,
        );
      }
      fixture.api.close();
    }
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'rotation conflicts require reload before resending with a fresh revision and key',
    (tester) async {
      var state = preferencesState();
      final requests = <({Json body, String key})>[];
      var gets = 0;
      final writes = syntheticClipboard(tester);
      final client = webhookClient(
        state: () => state,
        onKey: (body) async =>
            http.Response(jsonEncode({'secret': signingKey(3)}), 200),
        onRotate: (request, body) async {
          requests.add((body: body, key: request.headers['idempotency-key']!));
          final channels = (state['channels'] as List).cast<Json>();
          if (requests.length == 1) {
            state = {
              ...state,
              'channels': [
                for (final item in channels)
                  if (item['id'] == 'chan-hook')
                    {
                      ...item,
                      'revision': 'f' * 64,
                      'paused': false,
                      'failures': 0,
                    }
                  else
                    item,
              ],
            };
            return http.Response('', 409);
          }
          state = {
            ...state,
            'channels': [
              for (final item in channels)
                if (item['id'] == 'chan-hook')
                  {...item, 'revision': '1' * 64}
                else
                  item,
            ],
          };
          return http.Response('', 204);
        },
        onReload: () => gets += 1,
      );
      final fixture = await browserFixture(client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device, webhookKeys: true);
      final rotate = find.byKey(
        const ValueKey('notification-webhook-rotate-chan-hook'),
      );

      await tapOnScreen(tester, rotate);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();
      expect(requests, hasLength(1));
      expect(
        find.text('This webhook changed elsewhere. Reload to review it.'),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('notification-retry')), findsNothing);
      expect(find.byKey(const ValueKey('notification-reload')), findsOneWidget);
      await scrollTo(tester, rotate);
      expect(tester.widget<OutlinedButton>(rotate).onPressed, isNull);
      await scrollToTop(tester);
      final reload = find.byKey(const ValueKey('notification-reload'));
      await tapOnScreen(tester, reload);
      expect(reload, findsNothing);
      await scrollTo(tester, rotate);
      expect(tester.widget<OutlinedButton>(rotate).onPressed, isNotNull);

      await tapOnScreen(tester, rotate);
      expect(
        find.text('Rotate signing key for "Ops webhook"?'),
        findsOneWidget,
      );
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();
      expect(requests, hasLength(2));
      expect(requests.last.body, {
        'id': 'chan-hook',
        'revision': 'f' * 64,
        'confirm': true,
      });
      expect(requests.last.key, isNot(requests.first.key));
      expect(gets, 3);
      expect(writes, isEmpty);
      await scrollToTop(tester);
      expect(
        find.textContaining(
          'Signing key rotated for "Ops webhook" across all profiles.',
        ),
        findsOneWidget,
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'revoked sessions during rotation stop without retry or key fetch',
    (tester) async {
      var keyRequests = 0;
      final writes = syntheticClipboard(tester);
      final client = webhookClient(
        state: preferencesState,
        onKey: (body) async {
          keyRequests += 1;
          return http.Response(jsonEncode({'secret': signingKey(4)}), 200);
        },
        onRotate: (request, body) async => http.Response('', 401),
      );
      final fixture = await browserFixture(client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device, webhookKeys: true);
      final rotate = find.byKey(
        const ValueKey('notification-webhook-rotate-chan-hook'),
      );
      await tapOnScreen(tester, rotate);
      await tester.tap(find.byKey(const ValueKey('notification-confirm')));
      await tester.pumpAndSettle();
      expect(find.text('Your session ended. Sign in again.'), findsOneWidget);
      expect(find.byKey(const ValueKey('notification-retry')), findsNothing);
      expect(find.byKey(const ValueKey('notification-reload')), findsOneWidget);
      await scrollTo(tester, rotate);
      expect(tester.widget<OutlinedButton>(rotate).onPressed, isNull);
      expect(
        find.byKey(const ValueKey('notification-copy-to-clipboard')),
        findsNothing,
      );
      expect(keyRequests, 0);
      expect(writes, isEmpty);
      expectKeyNotRendered(tester, signingKey(4));
      expect(tester.takeException(), isNull);
    },
  );
}
