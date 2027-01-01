import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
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
      home: NotificationPreferencesScreen(key: key, api: api, device: device),
    ),
  );
  await tester.pumpAndSettle();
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
        find.textContaining('All channels require legacy delivery.'),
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
}
