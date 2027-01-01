import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/writing_guidance.dart';

const origin = 'https://vitae.example';
const scope = 'web_0123456789abcdef0123456789abcdef';
const resumeOwn = '- Keep it to one page.\n- Use plain verbs.';
const letterOwn = '- Three short paragraphs, about 200 words.';
const formalOwn = 'Plain and respectful, with no flourishes.';
const houseOwn = 'Use plain words and no em-dashes.';
const letterMine = 'Two short paragraphs, under 120 words.';
const houseMine = 'Use short sentences.';

final revisionA = 'a' * 64;
final revisionB = 'b' * 64;
final revisionC = 'c' * 64;

Json itemJson({
  required String key,
  required String name,
  required String about,
  String group = 'prompts',
  int version = 2,
  required String own,
  Json? mine,
}) => {
  'key': key,
  'name': name,
  'about': about,
  'group': group,
  'version': version,
  'own': own,
  'mine': mine,
};

List<Json> defaultItems() => [
  itemJson(
    key: 'tailor-resume',
    name: 'The resume',
    about: 'When a resume is tailored to a posting.',
    version: 2,
    own: resumeOwn,
  ),
  itemJson(
    key: 'write-cover-letter',
    name: 'The cover letter',
    about: 'When a cover letter is written, or written again.',
    version: 3,
    own: letterOwn,
    mine: {'text': letterMine, 'from': 2},
  ),
  itemJson(
    key: 'tone:FORMAL',
    name: 'The Formal tone',
    about:
        'What the tone means, for letters, emails and answers written in it.',
    group: 'shared',
    version: 1,
    own: formalOwn,
  ),
  itemJson(
    key: 'house-style',
    name: 'House style',
    about: 'For everything the AI writes, except the daily note.',
    group: 'shared',
    version: 4,
    own: houseOwn,
    mine: {'text': houseMine, 'from': 4},
  ),
];

Json guidanceState({String? revision, List<Json>? items}) => {
  'revision': revision ?? revisionA,
  'items': items ?? defaultItems(),
};

void expectBrowserRequest(http.Request request) {
  expect(request.url.origin, origin);
  expect(request.url.path, '/api/browser/v1/writing-guidance');
  expect(request.url.query, isEmpty);
  expect(request.headers['X-Vitae-Web-Session'], scope);
  expect(request.headers.containsKey('Authorization'), isFalse);
}

class GuidanceServer {
  GuidanceServer(this.state);

  Json state;
  final posts = <http.Request>[];
  final gets = <http.Request>[];
  http.Response Function(http.Request request, Json body)? onPost;
  String nextRevision = revisionB;

  void apply(Json body) {
    expect(body.keys.toSet(), {'revision', 'confirm', 'key', 'text'});
    expect(body['confirm'], isTrue);
    final items = List<Json>.from((state['items'] as List).cast<Json>());
    final index = items.indexWhere((item) => item['key'] == body['key']);
    expect(index, isNot(-1));
    final item = Map<String, dynamic>.from(items[index]);
    final text = (body['text'] as String).trim();
    if (text.isEmpty || text == (item['own'] as String).trim()) {
      item['mine'] = null;
    } else {
      item['mine'] = {'text': text, 'from': item['version']};
    }
    items[index] = item;
    state = {'revision': nextRevision, 'items': items};
  }

  late final MockClient client = MockClient((r) async {
    if (r.url.path == '/api/browser/v1/session') {
      expect(r.method, 'GET');
      return http.Response(jsonEncode({'id': scope}), 200);
    }
    expectBrowserRequest(r);
    if (r.method == 'GET') {
      gets.add(r);
      return http.Response.bytes(utf8.encode(jsonEncode(state)), 200);
    }
    expect(r.method, 'POST');
    posts.add(r);
    final body = jsonDecode(r.body) as Json;
    final handler = onPost;
    if (handler != null) return handler(r, body);
    apply(body);
    return http.Response('', 204);
  });
}

Future<({LiveApi api, Device device})> browserFixture(MockClient client) async {
  final api = LiveApi(origin, client: client);
  final device = await api.browserSession();
  return (api: api, device: device);
}

Future<void> pumpScreen(WidgetTester tester, LiveApi api, Device device) async {
  await tester.binding.setSurfaceSize(const Size(800, 1400));
  addTearDown(() => tester.binding.setSurfaceSize(null));
  await tester.pumpWidget(
    MaterialApp(
      home: WritingGuidanceScreen(api: api, device: device),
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

Finder byKey(String key) => find.byKey(ValueKey(key));

FilledButton submitButton(WidgetTester tester) =>
    tester.widget<FilledButton>(byKey('guidance-submit'));

OutlinedButton restoreButton(WidgetTester tester) =>
    tester.widget<OutlinedButton>(byKey('guidance-restore'));

String fieldText(WidgetTester tester) =>
    tester.widget<TextFormField>(byKey('guidance-text')).controller!.text;

bool fieldEnabled(WidgetTester tester) =>
    tester
        .widget<TextField>(
          find.descendant(
            of: byKey('guidance-text'),
            matching: find.byType(TextField),
          ),
        )
        .enabled ??
    true;

Future<void> enterGuidance(WidgetTester tester, String text) async {
  final field = byKey('guidance-text');
  await scrollTo(tester, field);
  await tester.enterText(field, text);
  await tester.pumpAndSettle();
}

Future<void> tapSubmit(WidgetTester tester) async {
  await tester.tap(byKey('guidance-submit'));
  await tester.pumpAndSettle();
}

Future<void> confirmDialog(WidgetTester tester, String label) async {
  await tester.tap(find.text(label));
  await tester.pumpAndSettle();
}

Finder badgeText(String key, String text) =>
    find.descendant(of: byKey(key), matching: find.text(text));

void main() {
  testWidgets('writing guidance lists groups, reviews, and retries exactly', (
    tester,
  ) async {
    final server = GuidanceServer(guidanceState());
    server.onPost = (request, body) {
      if (server.posts.length == 1) return http.Response('', 503);
      server.apply(body);
      return http.Response('', 204);
    };
    final fixture = await browserFixture(server.client);
    addTearDown(fixture.api.close);
    await pumpScreen(tester, fixture.api, fixture.device);

    expect(
      find.text(
        'Guidance applies to future writing across all profiles. Keep private details and credentials out of it.',
      ),
      findsOneWidget,
    );
    expect(find.text('What it writes'), findsOneWidget);
    expect(
      find.text('Shared: changed once, for every prompt that uses it'),
      findsOneWidget,
    );
    for (final name in [
      'The resume',
      'The cover letter',
      'The Formal tone',
      'House style',
    ]) {
      expect(find.text(name), findsOneWidget);
    }
    expect(
      badgeText('guidance-badge-write-cover-letter', 'Default updated'),
      findsOneWidget,
    );
    expect(badgeText('guidance-badge-house-style', 'Changed'), findsOneWidget);
    expect(byKey('guidance-badge-tailor-resume'), findsNothing);
    expect(byKey('guidance-text'), findsNothing);
    expect(byKey('guidance-submit'), findsNothing);

    await tapOnScreen(tester, byKey('guidance-item-write-cover-letter'));
    expect(find.text('How to write it'), findsOneWidget);
    expect(fieldText(tester), letterMine);
    expect(byKey('guidance-stale'), findsOneWidget);
    expect(
      find.text(
        "Vitae's own text for this has changed since you edited it. Yours is still the one in use. This is the new one; Restore default takes it.",
      ),
      findsOneWidget,
    );
    expect(
      find.text("Built from version 2. Vitae's own is now version 3."),
      findsOneWidget,
    );
    expect(tester.widget<Text>(byKey('guidance-new-default')).data, letterOwn);
    expect(badgeText('guidance-status', 'Default updated'), findsOneWidget);
    expect(
      find.text(
        'The output format and source handling rules stay fixed. Review generated text for accuracy.',
      ),
      findsOneWidget,
    );
    expect(submitButton(tester).onPressed, isNull);

    const edited = '  Two tight paragraphs, under 90 words.  ';
    await enterGuidance(tester, edited);
    expect(fieldText(tester), edited);
    expect(
      find.textContaining(
        " This is your text, which differs from Vitae's own.",
      ),
      findsOneWidget,
    );
    expect(submitButton(tester).onPressed, isNotNull);

    await tapSubmit(tester);
    expect(find.text('Save for all profiles?'), findsOneWidget);
    expect(
      find.text(
        'This guidance for The cover letter applies to all profiles. Future requests may send it to your AI provider. Existing documents stay unchanged.',
      ),
      findsOneWidget,
    );
    expect(find.text('Your saved text → your text'), findsOneWidget);
    expect(
      tester.widget<Text>(byKey('guidance-review-preview')).data,
      'Two tight paragraphs, under 90 words.',
    );
    await confirmDialog(tester, 'Cancel');
    expect(server.posts, isEmpty);
    expect(fieldText(tester), edited);
    expect(submitButton(tester).onPressed, isNotNull);

    await tapSubmit(tester);
    await confirmDialog(tester, 'Save for all profiles');
    expect(server.posts, hasLength(1));
    final first = server.posts.single;
    expect(jsonDecode(first.body), {
      'revision': revisionA,
      'confirm': true,
      'key': 'write-cover-letter',
      'text': 'Two tight paragraphs, under 90 words.',
    });
    expect(first.headers['idempotency-key'], isNotEmpty);
    expect(
      find.text(
        'Save unconfirmed. Retry the same guidance or reopen to check.',
      ),
      findsOneWidget,
    );
    expect(find.text('Retry same guidance'), findsOneWidget);
    expect(submitButton(tester).onPressed, isNotNull);
    expect(server.gets, hasLength(1));
    expect(fieldText(tester), edited);
    expect(fieldEnabled(tester), isFalse);

    await tapSubmit(tester);
    expect(server.posts, hasLength(2));
    expect(server.posts.last.body, first.body);
    expect(
      server.posts.last.headers['idempotency-key'],
      first.headers['idempotency-key'],
    );
    expect(server.gets, hasLength(2));
    expect(find.text('Guidance saved for all profiles.'), findsOneWidget);
    expect(find.text('Retry same guidance'), findsNothing);
    expect(submitButton(tester).onPressed, isNull);
    expect(fieldText(tester), 'Two tight paragraphs, under 90 words.');
    expect(fieldEnabled(tester), isTrue);
    expect(byKey('guidance-stale'), findsNothing);
    expect(badgeText('guidance-status', 'Changed'), findsOneWidget);
    expect(server.state['revision'], revisionB);
    final saved = (server.state['items'] as List).cast<Json>().firstWhere(
      (item) => item['key'] == 'write-cover-letter',
    );
    expect(saved['mine'], {
      'text': 'Two tight paragraphs, under 90 words.',
      'from': 3,
    });

    await tapOnScreen(tester, byKey('guidance-back'));
    expect(
      badgeText('guidance-badge-write-cover-letter', 'Changed'),
      findsOneWidget,
    );
    expect(byKey('guidance-submit'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'writing guidance conflict preserves drafts across reload and re-reviews',
    (tester) async {
      final server = GuidanceServer(guidanceState());
      server.nextRevision = revisionC;
      server.onPost = (request, body) {
        if (server.posts.length == 1) {
          server.state = guidanceState(
            revision: revisionB,
            items: [
              itemJson(
                key: 'tailor-resume',
                name: 'The resume',
                about: 'When a resume is tailored to a posting.',
                version: 2,
                own: resumeOwn,
                mine: {'text': 'Saved from another tab.', 'from': 2},
              ),
              itemJson(
                key: 'write-cover-letter',
                name: 'The cover letter',
                about: 'When a cover letter is written, or written again.',
                version: 3,
                own: letterOwn,
                mine: {'text': letterMine, 'from': 2},
              ),
              itemJson(
                key: 'tone:FORMAL',
                name: 'The Formal tone',
                about:
                    'What the tone means, for letters, emails and answers written in it.',
                group: 'shared',
                version: 1,
                own: formalOwn,
              ),
              itemJson(
                key: 'house-style',
                name: 'House style',
                about: 'For everything the AI writes, except the daily note.',
                group: 'shared',
                version: 4,
                own: houseOwn,
                mine: {'text': houseMine, 'from': 4},
              ),
            ],
          );
          return http.Response('', 409);
        }
        server.apply(body);
        return http.Response('', 204);
      };
      final fixture = await browserFixture(server.client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device);

      await tapOnScreen(tester, byKey('guidance-item-tailor-resume'));
      await enterGuidance(tester, '  My resume text.  ');
      await tapOnScreen(tester, byKey('guidance-back'));
      await tapOnScreen(tester, byKey('guidance-item-house-style'));
      await enterGuidance(tester, 'Use very short sentences.');
      await tapOnScreen(tester, byKey('guidance-back'));
      await tapOnScreen(tester, byKey('guidance-item-tailor-resume'));
      expect(fieldText(tester), '  My resume text.  ');

      await tapSubmit(tester);
      await confirmDialog(tester, 'Save for all profiles');
      expect(server.posts, hasLength(1));
      expect(jsonDecode(server.posts.single.body), {
        'revision': revisionA,
        'confirm': true,
        'key': 'tailor-resume',
        'text': 'My resume text.',
      });
      expect(
        find.text(
          'Writing guidance changed elsewhere. Reload to review your changes.',
        ),
        findsOneWidget,
      );
      expect(byKey('guidance-reload'), findsOneWidget);
      expect(submitButton(tester).onPressed, isNull);
      expect(fieldText(tester), '  My resume text.  ');
      expect(fieldEnabled(tester), isFalse);

      await tapOnScreen(tester, byKey('guidance-reload'));
      expect(
        find.text(
          'Writing guidance changed elsewhere. Reload to review your changes.',
        ),
        findsNothing,
      );
      expect(byKey('guidance-reload'), findsNothing);
      expect(fieldText(tester), '  My resume text.  ');
      expect(fieldEnabled(tester), isTrue);
      expect(badgeText('guidance-status', 'Changed'), findsOneWidget);
      expect(byKey('guidance-stale'), findsNothing);
      expect(submitButton(tester).onPressed, isNotNull);

      await tapSubmit(tester);
      expect(find.text('Your saved text → your text'), findsOneWidget);
      expect(find.text('Saved from another tab.'), findsOneWidget);
      expect(
        tester.widget<Text>(byKey('guidance-review-preview')).data,
        'My resume text.',
      );
      await confirmDialog(tester, 'Save for all profiles');
      expect(server.posts, hasLength(2));
      expect(jsonDecode(server.posts.last.body), {
        'revision': revisionB,
        'confirm': true,
        'key': 'tailor-resume',
        'text': 'My resume text.',
      });
      expect(
        server.posts.last.headers['idempotency-key'],
        isNot(server.posts.first.headers['idempotency-key']),
      );
      expect(find.text('Guidance saved for all profiles.'), findsOneWidget);
      expect(fieldText(tester), 'My resume text.');
      expect(submitButton(tester).onPressed, isNull);
      expect(server.gets, hasLength(3));
      expect(server.state['revision'], revisionC);

      await tapOnScreen(tester, byKey('guidance-back'));
      await tapOnScreen(tester, byKey('guidance-item-house-style'));
      expect(fieldText(tester), 'Use very short sentences.');
      expect(submitButton(tester).onPressed, isNotNull);
      expect(
        find.textContaining(
          " This is your text, which differs from Vitae's own.",
        ),
        findsOneWidget,
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'writing guidance restores with all-profile confirmation and empty text',
    (tester) async {
      final server = GuidanceServer(guidanceState());
      server.onPost = (request, body) {
        if (server.posts.length == 1) return http.Response('', 503);
        server.apply(body);
        return http.Response('', 204);
      };
      final fixture = await browserFixture(server.client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device);

      await tapOnScreen(tester, byKey('guidance-item-house-style'));
      expect(find.text('What it says'), findsOneWidget);
      expect(fieldText(tester), houseMine);
      expect(badgeText('guidance-status', 'Changed'), findsOneWidget);
      expect(find.textContaining(' This is your saved text.'), findsOneWidget);
      expect(
        find.text(
          'Shared guidance changes wording across tasks. Each task keeps its output format and source handling rules.',
        ),
        findsOneWidget,
      );
      expect(restoreButton(tester).onPressed, isNotNull);

      await tapOnScreen(tester, byKey('guidance-restore'));
      expect(find.text("Restore Vitae's own text?"), findsOneWidget);
      expect(
        find.text(
          'Your text for "House style" is replaced by Vitae\'s own, as this version has it, for all profiles. Anything already written with yours stays as it is.',
        ),
        findsOneWidget,
      );
      expect(find.text('Your unsaved edits will be discarded.'), findsNothing);
      await confirmDialog(tester, 'Cancel');
      expect(server.posts, isEmpty);
      expect(fieldText(tester), houseMine);

      await enterGuidance(tester, 'Draft that will be dropped.');
      expect(byKey('guidance-discard'), findsOneWidget);
      await tapOnScreen(tester, byKey('guidance-restore'));
      expect(
        find.text('Your unsaved edits will be discarded.'),
        findsOneWidget,
      );
      await confirmDialog(tester, 'Restore for all profiles');
      expect(server.posts, hasLength(1));
      final first = server.posts.single;
      expect(jsonDecode(first.body), {
        'revision': revisionA,
        'confirm': true,
        'key': 'house-style',
        'text': '',
      });
      expect(first.headers['idempotency-key'], isNotEmpty);
      expect(
        find.text(
          'Save unconfirmed. Retry the same guidance or reopen to check.',
        ),
        findsOneWidget,
      );
      expect(find.text('Retry same guidance'), findsOneWidget);
      expect(submitButton(tester).onPressed, isNotNull);
      expect(fieldText(tester), 'Draft that will be dropped.');
      expect(fieldEnabled(tester), isFalse);
      expect(server.gets, hasLength(1));

      await tapSubmit(tester);
      expect(server.posts, hasLength(2));
      expect(server.posts.last.body, first.body);
      expect(
        server.posts.last.headers['idempotency-key'],
        first.headers['idempotency-key'],
      );
      expect(
        find.text("Vitae's own text restored for all profiles."),
        findsOneWidget,
      );
      expect(fieldText(tester), houseOwn);
      expect(fieldEnabled(tester), isTrue);
      expect(
        badgeText('guidance-status', "Using Vitae's own text"),
        findsOneWidget,
      );
      expect(restoreButton(tester).onPressed, isNull);
      expect(submitButton(tester).onPressed, isNull);
      expect(byKey('guidance-discard'), findsNothing);
      expect(server.gets, hasLength(2));
      expect(
        (server.state['items'] as List).cast<Json>().firstWhere(
          (item) => item['key'] == 'house-style',
        )['mine'],
        isNull,
      );

      await tapOnScreen(tester, byKey('guidance-back'));
      await tapOnScreen(tester, byKey('guidance-item-write-cover-letter'));
      expect(byKey('guidance-stale'), findsOneWidget);
      expect(fieldText(tester), letterMine);
      await enterGuidance(tester, '   ');
      expect(
        find.textContaining(
          "0 of 4,000 characters. Empty restores Vitae's own text.",
        ),
        findsOneWidget,
      );
      expect(submitButton(tester).onPressed, isNotNull);

      await tapSubmit(tester);
      expect(
        find.text("Vitae's own text will be used for The cover letter."),
        findsOneWidget,
      );
      expect(byKey('guidance-review-preview'), findsNothing);
      await confirmDialog(tester, 'Save for all profiles');
      expect(server.posts, hasLength(3));
      final third = server.posts.last;
      expect(jsonDecode(third.body), {
        'revision': revisionB,
        'confirm': true,
        'key': 'write-cover-letter',
        'text': '',
      });
      expect(
        third.headers['idempotency-key'],
        isNot(first.headers['idempotency-key']),
      );
      expect(
        find.text("Vitae's own text restored for all profiles."),
        findsOneWidget,
      );
      expect(fieldText(tester), letterOwn);
      expect(
        badgeText('guidance-status', "Using Vitae's own text"),
        findsOneWidget,
      );
      expect(byKey('guidance-stale'), findsNothing);
      expect(restoreButton(tester).onPressed, isNull);
      expect(submitButton(tester).onPressed, isNull);
      expect(server.gets, hasLength(3));
      expect(
        (server.state['items'] as List).cast<Json>().firstWhere(
          (item) => item['key'] == 'write-cover-letter',
        )['mine'],
        isNull,
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'writing guidance validates 4000 UTF16 trimmed characters and discards edits',
    (tester) async {
      final server = GuidanceServer(guidanceState());
      final fixture = await browserFixture(server.client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device);

      await tapOnScreen(tester, byKey('guidance-item-tailor-resume'));
      expect(find.text('How to write it'), findsOneWidget);
      expect(fieldText(tester), resumeOwn);
      expect(
        badgeText('guidance-status', "Using Vitae's own text"),
        findsOneWidget,
      );
      expect(find.textContaining("This is Vitae's own text."), findsOneWidget);
      expect(restoreButton(tester).onPressed, isNull);
      expect(submitButton(tester).onPressed, isNull);
      expect(byKey('guidance-discard'), findsNothing);

      final fourThousand = 'a' * 4000;
      await enterGuidance(tester, fourThousand);
      expect(find.textContaining('4,000 of 4,000 characters.'), findsOneWidget);
      expect(
        find.text('Too long: keep it to 4,000 characters or fewer.'),
        findsNothing,
      );
      expect(submitButton(tester).onPressed, isNotNull);

      await enterGuidance(tester, '${fourThousand}a');
      expect(
        find.text('Too long: keep it to 4,000 characters or fewer.'),
        findsOneWidget,
      );
      expect(submitButton(tester).onPressed, isNull);

      final emoji = '😀' * 2000;
      expect(emoji.length, 4000);
      await enterGuidance(tester, emoji);
      expect(
        find.text('Too long: keep it to 4,000 characters or fewer.'),
        findsNothing,
      );
      expect(find.textContaining('4,000 of 4,000 characters.'), findsOneWidget);
      expect(submitButton(tester).onPressed, isNotNull);

      await enterGuidance(tester, '$emoji😀');
      expect(
        find.text('Too long: keep it to 4,000 characters or fewer.'),
        findsOneWidget,
      );
      expect(submitButton(tester).onPressed, isNull);

      await enterGuidance(tester, '  $fourThousand  ');
      expect(
        find.text('Too long: keep it to 4,000 characters or fewer.'),
        findsNothing,
      );
      expect(find.textContaining('4,000 of 4,000 characters.'), findsOneWidget);
      expect(submitButton(tester).onPressed, isNotNull);

      await enterGuidance(tester, '  ${fourThousand}a  ');
      expect(
        find.text('Too long: keep it to 4,000 characters or fewer.'),
        findsOneWidget,
      );
      expect(submitButton(tester).onPressed, isNull);

      await enterGuidance(tester, '  My own words.  ');
      expect(
        find.text('Too long: keep it to 4,000 characters or fewer.'),
        findsNothing,
      );
      expect(byKey('guidance-discard'), findsOneWidget);
      expect(submitButton(tester).onPressed, isNotNull);

      await tapOnScreen(tester, byKey('guidance-discard'));
      expect(fieldText(tester), resumeOwn);
      expect(byKey('guidance-discard'), findsNothing);
      expect(find.textContaining("This is Vitae's own text."), findsOneWidget);
      expect(submitButton(tester).onPressed, isNull);
      expect(server.posts, isEmpty);
      expect(server.gets, hasLength(1));
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'writing guidance shows safe loading errors and recovers on reload',
    (tester) async {
      var mode = 'unavailable';
      final client = MockClient((r) async {
        if (r.url.path == '/api/browser/v1/session') {
          return http.Response(jsonEncode({'id': scope}), 200);
        }
        expectBrowserRequest(r);
        return switch (mode) {
          'unavailable' => http.Response('', 503),
          'badRevision' => http.Response(
            jsonEncode({'revision': 'bad', 'items': defaultItems()}),
            200,
          ),
          'empty' => http.Response(
            jsonEncode({'revision': revisionA, 'items': <Json>[]}),
            200,
          ),
          'badGroup' => http.Response(
            jsonEncode({
              'revision': revisionA,
              'items': [
                itemJson(
                  key: 'tailor-resume',
                  name: 'The resume',
                  about: 'When a resume is tailored to a posting.',
                  group: 'other',
                  own: resumeOwn,
                ),
              ],
            }),
            200,
          ),
          'badMine' => http.Response(
            jsonEncode({
              'revision': revisionA,
              'items': [
                itemJson(
                  key: 'tailor-resume',
                  name: 'The resume',
                  about: 'When a resume is tailored to a posting.',
                  own: resumeOwn,
                  mine: {'text': '   ', 'from': 2},
                ),
              ],
            }),
            200,
          ),
          'badFrom' => http.Response(
            jsonEncode({
              'revision': revisionA,
              'items': [
                itemJson(
                  key: 'tailor-resume',
                  name: 'The resume',
                  about: 'When a resume is tailored to a posting.',
                  version: 2,
                  own: resumeOwn,
                  mine: {'text': 'Old text.', 'from': 0},
                ),
              ],
            }),
            200,
          ),
          'duplicate' => http.Response(
            jsonEncode({
              'revision': revisionA,
              'items': [
                itemJson(
                  key: 'tailor-resume',
                  name: 'The resume',
                  about: 'When a resume is tailored to a posting.',
                  own: resumeOwn,
                ),
                itemJson(
                  key: 'tailor-resume',
                  name: 'The resume again',
                  about: 'Duplicate key.',
                  own: resumeOwn,
                ),
              ],
            }),
            200,
          ),
          _ => http.Response(jsonEncode(guidanceState()), 200),
        };
      });
      final fixture = await browserFixture(client);
      addTearDown(fixture.api.close);
      await pumpScreen(tester, fixture.api, fixture.device);

      expect(
        find.text('Vitae is unavailable. Check the server and try again.'),
        findsOneWidget,
      );
      expect(byKey('guidance-reload'), findsOneWidget);
      expect(byKey('guidance-submit'), findsNothing);
      expect(tester.takeException(), isNull);

      for (final bad in [
        'badRevision',
        'empty',
        'badGroup',
        'badMine',
        'badFrom',
        'duplicate',
      ]) {
        mode = bad;
        await tapOnScreen(tester, byKey('guidance-reload'));
        expect(
          find.text(
            'Could not load writing guidance. Check the connection and try again.',
          ),
          findsOneWidget,
          reason: bad,
        );
        expect(byKey('guidance-reload'), findsOneWidget, reason: bad);
        expect(byKey('guidance-submit'), findsNothing, reason: bad);
        expect(tester.takeException(), isNull, reason: bad);
      }

      mode = 'ok';
      await tapOnScreen(tester, byKey('guidance-reload'));
      expect(find.text('What it writes'), findsOneWidget);
      expect(byKey('guidance-submit'), findsNothing);
      expect(byKey('guidance-reload'), findsNothing);
      expect(
        find.text(
          'Could not load writing guidance. Check the connection and try again.',
        ),
        findsNothing,
      );
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('small browser can edit guidance saved by a newer release', (
    tester,
  ) async {
    final server = GuidanceServer(
      guidanceState(
        items: [
          itemJson(
            key: 'tailor-resume',
            name: 'Résumé',
            about: 'Tailoring',
            version: 1,
            own: resumeOwn,
            mine: {'text': 'Newer wording.', 'from': 2},
          ),
        ],
      ),
    );
    final fixture = await browserFixture(server.client);
    addTearDown(fixture.api.close);
    await pumpScreen(tester, fixture.api, fixture.device);
    await tester.binding.setSurfaceSize(const Size(340, 640));
    await tester.pumpAndSettle();
    await tapOnScreen(tester, byKey('guidance-item-tailor-resume'));
    expect(fieldText(tester), 'Newer wording.');
    expect(restoreButton(tester).onPressed, isNotNull);
    expect(tester.takeException(), isNull);
  });

  testWidgets('writing guidance refuses non-browser devices', (tester) async {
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
      find.text('Writing guidance is available only in the signed-in web app.'),
      findsOneWidget,
    );
    expect(byKey('guidance-reload'), findsNothing);
    expect(byKey('guidance-submit'), findsNothing);
    expect(tester.takeException(), isNull);
  });
}
