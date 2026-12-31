import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/writing_settings.dart';

const origin = 'https://vitae.example';
const scope = 'web_0123456789abcdef0123456789abcdef';

Json writingValues([Map<String, String> overrides = const {}]) => {
  'aiTimeoutSeconds': '',
  'aiThinking': 'auto',
  'creativity': 'FAITHFUL',
  'strict': 'true',
  'docLanguage': '',
  'paper': 'A4',
  'dateFormat': 'DAY_MONTH_YEAR',
  'includeRefs': 'false',
  'entrySkills': 'true',
  ...overrides,
};

Json writingState({
  String? revision,
  List<String>? languages,
  Map<String, String> overrides = const {},
}) => {
  'revision': revision ?? 'a' * 64,
  'languages': languages ?? const ['English', 'Dutch', 'German'],
  'values': writingValues(overrides),
};

Json withChanges(Json state, Json changes, String revision) => {
  ...state,
  'revision': revision,
  'values': {...(state['values'] as Json), ...changes},
};

Future<({LiveApi api, Device device})> browserFixture(MockClient client) async {
  final api = LiveApi(origin, client: client);
  final device = await api.browserSession();
  return (api: api, device: device);
}

void expectBrowserRequest(http.Request request) {
  expect(request.url.origin, origin);
  expect(request.url.path, '/api/browser/v1/writing-settings');
  expect(request.url.query, isEmpty);
  expect(request.headers['X-Vitae-Web-Session'], scope);
  expect(request.headers.containsKey('Authorization'), isFalse);
}

Future<void> pumpScreen(WidgetTester tester, LiveApi api, Device device) async {
  await tester.binding.setSurfaceSize(const Size(800, 1300));
  addTearDown(() => tester.binding.setSurfaceSize(null));
  await tester.pumpWidget(
    MaterialApp(
      home: WritingSettingsScreen(api: api, device: device),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> scrollTo(WidgetTester tester, Finder finder) async {
  await tester.scrollUntilVisible(
    finder,
    240,
    scrollable: find.byType(Scrollable).first,
  );
  await tester.pumpAndSettle();
}

Future<void> tapOnScreen(WidgetTester tester, Finder finder) async {
  await scrollTo(tester, finder);
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

Future<void> choose(WidgetTester tester, String field, String option) async {
  await tapOnScreen(tester, find.byKey(ValueKey('writing-$field')));
  await tester.tap(find.text(option).last);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('writing settings review, exact retry, and reload after save', (
    tester,
  ) async {
    var state = writingState(languages: const ['English', 'Dutch', 'German']);
    final posts = <http.Request>[];
    final gets = <http.Request>[];
    final client = MockClient((r) async {
      if (r.url.path == '/api/browser/v1/session') {
        return http.Response(jsonEncode({'id': scope}), 200);
      }
      expectBrowserRequest(r);
      if (r.method == 'GET') {
        gets.add(r);
        return http.Response(jsonEncode(state), 200);
      }
      posts.add(r);
      final body = jsonDecode(r.body) as Json;
      if (posts.length == 1) return http.Response('', 503);
      final changes = body['changes'] as Json;
      final languages = List<String>.from(state['languages'] as List);
      final language = changes['docLanguage'];
      if (language is String && !languages.contains(language)) {
        languages.add(language);
      }
      state = {
        ...withChanges(state, changes, 'b' * 64),
        'languages': languages,
      };
      return http.Response('', 204);
    });
    final fixture = await browserFixture(client);
    addTearDown(fixture.api.close);
    await pumpScreen(tester, fixture.api, fixture.device);

    expect(
      find.text(
        'These defaults apply to all profiles, including existing drafts. Sent snapshots stay unchanged.',
      ),
      findsOneWidget,
    );
    final submit = find.byKey(const ValueKey('writing-submit'));
    expect(tester.widget<FilledButton>(submit).onPressed, isNull);

    final timeout = find.byKey(const ValueKey('writing-timeout'));
    await scrollTo(tester, timeout);
    await tester.enterText(timeout, '60');
    await tester.pump();
    await choose(tester, 'aiThinking', 'Off');
    await choose(tester, 'creativity', 'Expressive');
    await tapOnScreen(tester, find.byKey(const ValueKey('writing-strict')));
    await choose(tester, 'paper', 'US Letter');
    await choose(tester, 'dateFormat', 'September 27, 2026');
    await choose(tester, 'docLanguage', 'Other language…');
    final custom = find.byKey(const ValueKey('writing-custom-language'));
    await scrollTo(tester, custom);
    await tester.enterText(custom, '  Hebrew  ');
    await tester.pump();
    await tapOnScreen(
      tester,
      find.byKey(const ValueKey('writing-includeRefs')),
    );
    await tapOnScreen(
      tester,
      find.byKey(const ValueKey('writing-entrySkills')),
    );

    await tapOnScreen(tester, submit);
    expect(find.text('These changes apply to all profiles.'), findsOneWidget);
    for (final line in [
      'Timeout, in seconds: Default → 60 seconds',
      'Thinking: Automatic → Off',
      'Creativity: Faithful → Expressive',
      'Never invent experience: On → Off',
      "Write documents in: The posting's language → Hebrew",
      'Paper size: A4 → US Letter',
      'Date format: 27 September 2026 → September 27, 2026',
      'Include references: Off → On',
      "Show each entry's skills: On → Off",
    ]) {
      expect(find.text(line), findsOneWidget);
    }
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(posts, isEmpty);

    await tapOnScreen(tester, submit);
    await tester.tap(find.text('Save for all profiles'));
    await tester.pumpAndSettle();
    expect(posts, hasLength(1));
    final first = posts.single;
    expect(jsonDecode(first.body), {
      'revision': 'a' * 64,
      'confirm': true,
      'changes': {
        'aiTimeoutSeconds': '60',
        'aiThinking': 'off',
        'creativity': 'EXPRESSIVE',
        'strict': 'false',
        'docLanguage': 'Hebrew',
        'paper': 'LETTER',
        'dateFormat': 'MONTH_DAY_YEAR',
        'includeRefs': 'true',
        'entrySkills': 'false',
      },
    });
    expect(first.headers['idempotency-key'], isNotEmpty);
    expect(
      find.text(
        'Save unconfirmed. Retry the same changes or reopen settings to check.',
      ),
      findsOneWidget,
    );
    expect(find.text('Retry same changes'), findsOneWidget);
    expect(tester.widget<FilledButton>(submit).onPressed, isNotNull);
    expect(gets, hasLength(1));

    await tapOnScreen(tester, submit);
    expect(posts, hasLength(2));
    expect(posts.last.body, first.body);
    expect(
      posts.last.headers['idempotency-key'],
      first.headers['idempotency-key'],
    );
    expect(gets, hasLength(2));
    expect(
      find.text('Writing settings saved for all profiles.'),
      findsOneWidget,
    );
    expect(find.text('Retry same changes'), findsNothing);
    expect(tester.widget<FilledButton>(submit).onPressed, isNull);
    expect(
      state['values'],
      writingValues({
        'aiTimeoutSeconds': '60',
        'aiThinking': 'off',
        'creativity': 'EXPRESSIVE',
        'strict': 'false',
        'docLanguage': 'Hebrew',
        'paper': 'LETTER',
        'dateFormat': 'MONTH_DAY_YEAR',
        'includeRefs': 'true',
        'entrySkills': 'false',
      }),
    );
    expect(state['languages'], contains('Hebrew'));
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'writing settings reload on 409 and confirm retained edits with a new key',
    (tester) async {
      var state = writingState();
      final posts = <http.Request>[];
      final client = MockClient((r) async {
        if (r.url.path == '/api/browser/v1/session') {
          return http.Response(jsonEncode({'id': scope}), 200);
        }
        expectBrowserRequest(r);
        if (r.method == 'GET') return http.Response(jsonEncode(state), 200);
        posts.add(r);
        final body = jsonDecode(r.body) as Json;
        if (posts.length == 1) {
          state = writingState(
            revision: 'b' * 64,
            overrides: const {'paper': 'LETTER', 'aiThinking': 'off'},
          );
          return http.Response('', 409);
        }
        state = withChanges(state, body['changes'] as Json, 'c' * 64);
        return http.Response('', 204);
      });
      final fixture = await browserFixture(client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device);

      final submit = find.byKey(const ValueKey('writing-submit'));
      await choose(tester, 'creativity', 'Expressive');
      await choose(tester, 'paper', 'US Letter');
      await tapOnScreen(tester, submit);
      await tester.tap(find.text('Save for all profiles'));
      await tester.pumpAndSettle();
      expect(posts, hasLength(1));
      expect(
        find.text(
          'Writing settings changed elsewhere. Reload to review your changes.',
        ),
        findsOneWidget,
      );
      expect(find.text('Reload settings'), findsOneWidget);
      expect(tester.widget<FilledButton>(submit).onPressed, isNull);

      await tapOnScreen(tester, find.byKey(const ValueKey('writing-reload')));
      expect(find.text('Reload settings'), findsNothing);
      expect(
        find.text(
          'Writing settings changed elsewhere. Reload to review your changes.',
        ),
        findsNothing,
      );
      expect(tester.widget<FilledButton>(submit).onPressed, isNotNull);

      await tapOnScreen(tester, submit);
      expect(find.text('Creativity: Faithful → Expressive'), findsOneWidget);
      expect(find.textContaining('Paper size:'), findsNothing);
      await tester.tap(find.text('Save for all profiles'));
      await tester.pumpAndSettle();
      expect(posts, hasLength(2));
      expect(jsonDecode(posts.last.body), {
        'revision': 'b' * 64,
        'confirm': true,
        'changes': {'creativity': 'EXPRESSIVE'},
      });
      expect(
        posts.last.headers['idempotency-key'],
        isNot(posts.first.headers['idempotency-key']),
      );
      expect(
        find.text('Writing settings saved for all profiles.'),
        findsOneWidget,
      );
      expect(
        state['values'],
        writingValues({
          'aiThinking': 'off',
          'paper': 'LETTER',
          'creativity': 'EXPRESSIVE',
        }),
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('writing settings show safe loading errors and recover on reload', (
    tester,
  ) async {
    var mode = 'unavailable';
    final client = MockClient((r) async {
      if (r.url.path == '/api/browser/v1/session') {
        return http.Response(jsonEncode({'id': scope}), 200);
      }
      expectBrowserRequest(r);
      return switch (mode) {
        'unavailable' => http.Response('', 503),
        'malformed' => http.Response(
          jsonEncode({
            'revision': 'bad',
            'languages': <String>[],
            'values': <String, String>{},
          }),
          200,
        ),
        _ => http.Response(jsonEncode(writingState()), 200),
      };
    });
    final fixture = await browserFixture(client);
    addTearDown(fixture.api.close);
    await pumpScreen(tester, fixture.api, fixture.device);

    expect(
      find.text('Vitae is unavailable. Check the server and try again.'),
      findsOneWidget,
    );
    expect(find.text('Reload settings'), findsOneWidget);
    expect(find.byKey(const ValueKey('writing-submit')), findsNothing);
    expect(tester.takeException(), isNull);

    mode = 'malformed';
    await tapOnScreen(tester, find.byKey(const ValueKey('writing-reload')));
    expect(
      find.text(
        'Could not load writing settings. Check the connection and try again.',
      ),
      findsOneWidget,
    );
    expect(find.text('Reload settings'), findsOneWidget);
    expect(tester.takeException(), isNull);

    mode = 'ok';
    await tapOnScreen(tester, find.byKey(const ValueKey('writing-reload')));
    expect(
      find.text(
        'These defaults apply to all profiles, including existing drafts. Sent snapshots stay unchanged.',
      ),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('writing-submit')), findsOneWidget);
    expect(find.text('Reload settings'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'writing settings validate the timeout range and 60 UTF16 language limit',
    (tester) async {
      final client = MockClient((r) async {
        if (r.url.path == '/api/browser/v1/session') {
          return http.Response(jsonEncode({'id': scope}), 200);
        }
        expectBrowserRequest(r);
        return http.Response(jsonEncode(writingState()), 200);
      });
      final fixture = await browserFixture(client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device);

      final submit = find.byKey(const ValueKey('writing-submit'));
      FilledButton button() => tester.widget<FilledButton>(submit);
      const timeoutError =
          'Enter a whole number from 5 to 3600, or leave empty for the default.';
      final timeout = find.byKey(const ValueKey('writing-timeout'));
      await scrollTo(tester, timeout);

      await tester.enterText(timeout, '4');
      await tester.pump();
      expect(find.text(timeoutError), findsOneWidget);
      expect(button().onPressed, isNull);

      await tester.enterText(timeout, '5.5');
      await tester.pump();
      expect(find.text(timeoutError), findsOneWidget);
      expect(button().onPressed, isNull);

      await tester.enterText(timeout, '3601');
      await tester.pump();
      expect(find.text(timeoutError), findsOneWidget);
      expect(button().onPressed, isNull);

      await tester.enterText(timeout, '3600');
      await tester.pump();
      expect(find.text(timeoutError), findsNothing);
      expect(button().onPressed, isNotNull);

      await tester.enterText(timeout, '60');
      await tester.pump();
      expect(button().onPressed, isNotNull);

      await choose(tester, 'docLanguage', 'Other language…');
      final custom = find.byKey(const ValueKey('writing-custom-language'));
      await scrollTo(tester, custom);
      final sixty = '😀' * 30;
      expect(sixty.length, 60);
      await tester.enterText(custom, sixty);
      await tester.pump();
      expect(find.text('Use 60 characters or fewer.'), findsNothing);
      expect(button().onPressed, isNotNull);

      await tester.enterText(custom, '$sixty😀');
      await tester.pump();
      expect(find.text('Use 60 characters or fewer.'), findsOneWidget);
      expect(button().onPressed, isNull);

      await tester.enterText(custom, '  Hebrew  ');
      await tester.pump();
      expect(find.text('Use 60 characters or fewer.'), findsNothing);
      expect(button().onPressed, isNotNull);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('writing settings refuse non-browser devices', (tester) async {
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
    expect(
      find.text(
        'Writing settings are available only in the signed-in web app.',
      ),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('writing-reload')), findsNothing);
    expect(find.byKey(const ValueKey('writing-submit')), findsNothing);
    expect(tester.takeException(), isNull);
  });
}
