import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/custom_sections.dart';

const origin = 'https://vitae.example';
const heading = {
  'id': 's1',
  'title': 'Awards',
  'format': 'LINES',
  'countsAs': 'EDUCATION',
};
final revision = 'a' * 64;
Json item(String id) => {
  'id': id,
  'title': 'Award $id',
  'subtitle': 'Keep',
  'startYear': 2021,
  'startMonth': null,
  'endYear': null,
  'endMonth': null,
  'current': true,
  'details': 'First\nSecond',
  'link': '',
  'onResumes': true,
};
Json detail(List<Json> items) => {
  ...heading,
  'revision': revision,
  'items': items,
};
http.Response data(Json body) => http.Response.bytes(
  utf8.encode(jsonEncode({'profileId': 'p', ...body})),
  200,
);
http.Response list({bool empty = false}) => data({
  'sections': [if (!empty) heading],
});

Future<void> open(
  WidgetTester t,
  Future<http.Response> Function(http.Request) send, {
  bool writable = true,
  bool select = true,
  bool changeFormat = false,
  bool Function()? current,
}) async {
  await t.binding.setSurfaceSize(const Size(360, 760));
  addTearDown(() => t.binding.setSurfaceSize(null));
  await t.pumpWidget(
    MaterialApp(
      home: CustomSectionsScreen(
        api: LiveApi(origin, client: MockClient(send)),
        device: Device(Uri.parse(origin), 'token'),
        profile: 'p',
        writable: writable,
        changeFormat: changeFormat,
        current: current,
      ),
    ),
  );
  await t.pumpAndSettle();
  if (select) await tap(t, find.text('Awards'));
}

Future<void> tap(WidgetTester t, Finder target) async {
  await t.ensureVisible(target);
  await t.pumpAndSettle();
  await t.tap(target);
  await t.pumpAndSettle();
}

void checkPair(List<http.Request> writes, Json first, Json last) {
  expect(writes, hasLength(2));
  expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
  expect(
    writes.first.headers['Idempotency-Key'],
    writes.last.headers['Idempotency-Key'],
  );
  for (final r in writes) {
    expect(r.url.path, '/api/mobile/v1/profile/custom-sections');
    expect(r.url.queryParameters, {'profileId': 'p'});
    expect(r.headers['Authorization'], 'Bearer token');
  }
  expect(jsonDecode(writes.first.body), first);
  expect(jsonDecode(writes.last.body), last);
}

void main() {
  final title = find.byKey(const ValueKey('custom-title'));
  final menu = find.byTooltip('Manage item');
  final scope = {'sectionId': 's1', 'revision': revision};
  for (final scenario in [
    'retry',
    'scope change',
    'stale preview',
    'conflict',
    'bad count',
  ]) {
    testWidgets('format preview and confirmation: $scenario', (t) async {
      var active = true;
      var saved = false;
      final writes = <http.Request>[];
      await open(
        t,
        (r) async {
          if (r.url.path.endsWith('/custom-sections')) {
            expect(r.method, 'GET');
            if (!r.url.queryParameters.containsKey('sectionId')) return list();
            return data({
              'section': {
                ...detail([item('1')]),
                if (saved) 'format': 'INLINE',
              },
            });
          }
          expect(r.url.path, '/api/mobile/v1/profile/custom-section-format');
          expect(r.url.queryParameters, {'profileId': 'p', 'sectionId': 's1'});
          if (r.method == 'GET') {
            return data({
              ...scope,
              if (scenario == 'stale preview') 'revision': 'd' * 64,
              'drafts': scenario == 'bad count' ? 101 : 2,
              'draftRevision': 'b' * 64,
            });
          }
          writes.add(r);
          if (scenario == 'conflict') return http.Response('', 409);
          if (writes.length == 1) return http.Response('', 503);
          saved = true;
          return http.Response('', 204);
        },
        changeFormat: true,
        current: () => active,
      );
      await tap(t, find.text('Edit section'));
      await tap(t, find.byKey(const ValueKey('custom-format')));
      await tap(t, find.text('Inline').last);
      await tap(t, find.text('Save'));
      if (scenario == 'bad count' || scenario == 'stale preview') {
        expect(find.text('Change format'), findsNothing);
        expect(
          find.textContaining(
            scenario == 'bad count' ? 'Could not check' : 'section changed',
          ),
          findsOneWidget,
        );
        expect(writes, isEmpty);
        return;
      }
      expect(find.textContaining('2 draft résumés'), findsOneWidget);
      await tap(t, find.text('Keep editing'));
      expect(writes, isEmpty);
      await tap(t, find.text('Save'));
      if (scenario == 'scope change') active = false;
      await tap(t, find.text('Change format'));
      if (!active) {
        expect(writes, isEmpty);
        return;
      }
      expect(jsonDecode(writes.single.body), {
        'revision': revision,
        'draftRevision': 'b' * 64,
        'confirmDrafts': true,
        'title': 'Awards',
        'format': 'INLINE',
        'countsAs': 'EDUCATION',
      });
      expect(find.text('View unconfirmed edit'), findsOneWidget);
      if (scenario == 'conflict') {
        expect(find.text('Retry change'), findsNothing);
        expect(find.textContaining('Reload before changing'), findsOneWidget);
        return;
      }
      await tap(t, find.text('Retry change'));
      expect(writes, hasLength(2));
      expect(writes.first.body, writes.last.body);
      expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        writes.first.headers['Idempotency-Key'],
        writes.last.headers['Idempotency-Key'],
      );
      expect(find.text('Inline · 1 item'), findsOneWidget);
    });
  }
  testWidgets('read-only users can inspect a section and its items', (t) async {
    final requests = <http.Request>[];
    await open(t, (r) async {
      requests.add(r);
      return requests.length == 1
          ? list()
          : data({
              'section': detail([item('1')]),
            });
    }, writable: false);
    expect(requests.last.url.queryParameters, {
      'profileId': 'p',
      'sectionId': 's1',
    });
    expect(find.byTooltip('Add item'), findsNothing);
    expect(menu, findsNothing);
    expect(find.text('Delete section'), findsNothing);
    await tap(t, find.text('Award 1'));
    expect(find.text('Save'), findsNothing);
    await t.pageBack();
    await t.pumpAndSettle();
    await tap(t, find.text('Section details'));
    expect(
      find.textContaining('Switching formats updates drafts'),
      findsOneWidget,
    );
    expect(find.text('Save'), findsNothing);
    expect(requests.map((r) => r.method), ['GET', 'GET']);
  });

  testWidgets('section creation opens the returned ID and save omits format', (
    t,
  ) async {
    final writes = <http.Request>[];
    await open(t, (r) async {
      if (r.method == 'GET') {
        if (!r.url.queryParameters.containsKey('sectionId')) {
          return list(empty: true);
        }
        return data({
          'section': {
            ...detail([]),
            'format': 'ENTRIES',
            'countsAs': 'EXTRA_ACTIVITIES',
          },
        });
      }
      writes.add(r);
      return writes.length == 1
          ? http.Response('{"id":"s1"}', 200)
          : http.Response('', 204);
    }, select: false);
    await tap(t, find.byTooltip('Add section'));
    await t.enterText(title, ' Awards ');
    await tap(t, find.text('Save'));
    await tap(t, find.text('Edit section'));
    await t.enterText(title, 'Honors');
    await tap(t, find.text('Save'));
    expect(jsonDecode(writes.first.body), {
      'action': 'CREATE',
      'title': 'Awards',
      'format': 'ENTRIES',
      'countsAs': 'EXTRA_ACTIVITIES',
    });
    expect(jsonDecode(writes.last.body), {
      'action': 'SAVE',
      ...scope,
      'title': 'Honors',
      'countsAs': 'EXTRA_ACTIVITIES',
    });
    expect(
      writes.last.headers['Idempotency-Key'],
      isNot(writes.first.headers['Idempotency-Key']),
    );
  });

  testWidgets('created item opens by ID and preserves hidden fields on save', (
    t,
  ) async {
    final writes = <http.Request>[];
    await open(t, (r) async {
      if (r.method == 'GET') {
        if (!r.url.queryParameters.containsKey('sectionId')) return list();
        return data({
          'section': detail([item('1'), if (writes.isNotEmpty) item('2')]),
        });
      }
      writes.add(r);
      return writes.length == 1
          ? http.Response('{"id":"2"}', 200)
          : http.Response('', 204);
    });
    await tap(t, find.byTooltip('Add item'));
    expect(find.text('Award 2'), findsOneWidget);
    await t.enterText(title, '**Award**\nUpdated');
    await tap(t, find.byKey(const ValueKey('custom-onResumes')));
    await tap(t, find.text('Save'));
    expect(jsonDecode(writes.first.body), {
      'action': 'CREATE_ITEM',
      ...scope,
      'title': '',
    });
    expect(jsonDecode(writes.last.body), {
      'action': 'SAVE_ITEM',
      ...scope,
      'item': {...item('2'), 'title': '**Award**\nUpdated', 'onResumes': false},
    });
  });

  testWidgets('failed reload and conflicting retry retain the original edit', (
    t,
  ) async {
    final writes = <http.Request>[];
    await open(t, (r) async {
      if (r.method == 'GET') {
        if (writes.length == 1) return http.Response('', 503);
        return r.url.queryParameters.containsKey('sectionId')
            ? data({
                'section': detail([item('1')]),
              })
            : list();
      }
      writes.add(r);
      return http.Response('', writes.length == 1 ? 502 : 409);
    });
    await tap(t, find.text('Award 1'));
    await t.enterText(title, 'My unsaved edit');
    await tap(t, find.text('Save'));
    await tap(t, find.text('Reload sections'));
    await tap(t, find.text('Retry change'));
    final body = {
      'action': 'SAVE_ITEM',
      ...scope,
      'item': {...item('1'), 'title': 'My unsaved edit'},
    };
    checkPair(writes, body, body);
    expect(find.text('Retry change'), findsNothing);
    await tap(t, find.text('Reload sections'));
    await tap(t, find.text('View unconfirmed edit'));
    expect(find.text('My unsaved edit'), findsOneWidget);
    expect(find.text('Save'), findsNothing);
  });

  testWidgets('reordering retries the full permutation and key', (t) async {
    final writes = <http.Request>[];
    await open(t, (r) async {
      if (r.method == 'GET') {
        if (!r.url.queryParameters.containsKey('sectionId')) return list();
        return data({
          'section': detail(
            writes.length == 2
                ? [item('2'), item('1')]
                : [item('1'), item('2')],
          ),
        });
      }
      writes.add(r);
      return http.Response('', writes.length == 1 ? 502 : 204);
    });
    await tap(t, menu.first);
    await tap(t, find.text('Move down'));
    await tap(t, find.byTooltip('All sections'));
    await tap(t, find.text('Stay'));
    await tap(t, find.text('Retry change'));
    final body = {
      'action': 'REORDER',
      ...scope,
      'ids': ['2', '1'],
    };
    checkPair(writes, body, body);
    expect(
      t.getTopLeft(find.text('Award 2')).dy,
      lessThan(t.getTopLeft(find.text('Award 1')).dy),
    );
  });

  for (final whole in [false, true]) {
    testWidgets(
      'lost ${whole ? 'section' : 'item'} removal recovers exact Undo',
      (t) async {
        final writes = <http.Request>[];
        final snapshot = detail([item('1')]);
        await open(t, (r) async {
          if (r.method == 'GET') {
            final missing = writes.length == 1;
            if (!r.url.queryParameters.containsKey('sectionId')) {
              return list(empty: whole && missing);
            }
            return data({'section': missing ? detail([]) : snapshot});
          }
          writes.add(r);
          return http.Response('', writes.length == 1 ? 502 : 204);
        });
        if (whole) {
          await tap(t, find.text('Delete section'));
          await tap(t, find.text('Delete'));
        } else {
          await tap(t, menu);
          await tap(t, find.text('Remove'));
          await tap(t, find.text('Remove'));
        }
        await tap(t, find.text('Reload sections'));
        await tap(t, find.text('Undo'));
        final original = whole
            ? {'section': snapshot}
            : {...scope, 'item': item('1')};
        checkPair(
          writes,
          {'action': whole ? 'REMOVE' : 'REMOVE_ITEM', ...original},
          {'action': whole ? 'RESTORE' : 'RESTORE_ITEM', ...original},
        );
        expect(find.text('Award 1'), findsOneWidget);
        expect(find.text('Undo'), findsNothing);
      },
    );
  }

  testWidgets('incomplete item snapshots cannot be used for deletion', (
    t,
  ) async {
    final incomplete = item('1')..remove('endMonth');
    await open(
      t,
      (r) async => r.url.queryParameters.containsKey('sectionId')
          ? data({
              'section': detail([incomplete]),
            })
          : list(),
    );
    expect(find.text('Delete section'), findsNothing);
    expect(find.text('Reload sections'), findsOneWidget);
  });
}
