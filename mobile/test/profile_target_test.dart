import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/profile_target.dart';
import 'package:vitae_mobile/features/workplace_form.dart';

const server = 'https://vitae.example';
const workplace = {
  'modes': ['ONSITE', 'REMOTE'],
  'radiusKm': 25,
  'otherPlaces': ['Paris'],
  'remoteOpenTo': 'country',
  'remoteCountries': ['fr'],
  'relocate': false,
  'relocatePlaces': ['Berlin'],
};
Json view({
  int version = 1,
  bool seen = false,
  Json? levels,
  Json answers = workplace,
}) => {
  'profileId': 'p1',
  'revision': '$version' * 64,
  'seen': seen,
  'levels': levels,
  'workplace': answers,
};
http.Response reply(Json data) =>
    http.Response.bytes(utf8.encode(jsonEncode(data)), 200);

Future<void> open(
  WidgetTester tester,
  http.Response Function(http.Request) handle, {
  bool writable = true,
}) async {
  await tester.binding.setSurfaceSize(const Size(350, 720));
  addTearDown(() => tester.binding.setSurfaceSize(null));
  final api = LiveApi(
    server,
    client: MockClient((r) async {
      expect(r.url.path, '/api/mobile/v1/profile/target');
      expect(r.url.queryParameters, {'profileId': 'p1'});
      expect(r.headers['Authorization'], 'Bearer token');
      return handle(r);
    }),
  );
  await tester.pumpWidget(
    MaterialApp(
      home: ProfileTargetScreen(
        api: api,
        device: Device(Uri.parse(server), 'token'),
        profile: 'p1',
        name: 'Writer',
        writable: writable,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> tap(WidgetTester tester, Finder finder) async {
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('a reader can inspect the workplace without acknowledging it', (
    tester,
  ) async {
    final requests = <String>[];
    await open(tester, (r) {
      requests.add(r.method);
      return reply(view(levels: {'from': 'junior', 'to': 'mid'}));
    }, writable: false);
    expect(find.text('Entry level to Mid level'), findsOneWidget);
    await tap(tester, find.text('Experience levels'));
    expect(find.text('Save levels'), findsNothing);
    await tap(tester, find.text('Workplace'));
    expect(
      tester.widget<WorkplaceForm>(find.byType(WorkplaceForm)).writable,
      isFalse,
    );
    expect(requests, ['GET']);
  });

  testWidgets(
    'opening acknowledges once, then saves with the refreshed revision',
    (tester) async {
      final writes = <Json>[];
      await open(tester, (r) {
        if (r.method == 'GET') {
          return reply(
            view(
              version: 1 + writes.length,
              seen: writes.isNotEmpty,
              answers: writes.length < 2
                  ? workplace
                  : writes.last['workplace'] as Json,
            ),
          );
        }
        writes.add(jsonDecode(r.body) as Json);
        return http.Response('', 204);
      });
      expect(writes, isEmpty);
      await tap(tester, find.text('Workplace'));
      expect(writes.single, {'action': 'SEEN', 'revision': '1' * 64});
      await tester.pageBack();
      await tester.pumpAndSettle();
      expect(find.text('Review where you want to work.'), findsNothing);
      await tap(tester, find.text('Workplace'));
      expect(writes, hasLength(1));
      final answers = {...workplace, 'radiusKm': 100};
      await tap(tester, find.byKey(const ValueKey('workplace-radius')));
      await tap(tester, find.text('Within 100 km').last);
      await tap(tester, find.text('Save workplace'));
      expect(writes.last, {
        'action': 'WORKPLACE',
        'revision': '2' * 64,
        'workplace': answers,
      });
      await tap(tester, find.text('Workplace'));
      expect(
        tester.widget<WorkplaceForm>(find.byType(WorkplaceForm)).initial,
        answers,
      );
      expect(writes, hasLength(2));
    },
  );

  testWidgets(
    'uncertain level save retries the same body and key, then reloads',
    (tester) async {
      final writes = <http.Request>[];
      await open(tester, (r) {
        if (r.method == 'GET') {
          return reply(
            writes.isEmpty
                ? view()
                : view(version: 2, levels: {'from': 'mid', 'to': 'senior'}),
          );
        }
        writes.add(r);
        return http.Response('', writes.length == 1 ? 502 : 204);
      });
      await tap(tester, find.text('Experience levels'));
      final pickers = find.byType(DropdownButtonFormField<String>);
      await tap(tester, pickers.first);
      await tap(tester, find.text('Senior').last);
      expect(
        tester
            .widget<FilledButton>(
              find.widgetWithText(FilledButton, 'Save levels'),
            )
            .onPressed,
        isNull,
      );
      await tap(tester, pickers.last);
      await tap(tester, find.text('Mid level').last);
      await tap(tester, find.text('Save levels'));
      expect(jsonDecode(writes.single.body), {
        'revision': '1' * 64,
        'action': 'LEVELS',
        'levels': {'from': 'senior', 'to': 'mid'},
      });
      await tap(tester, find.text('Workplace'));
      expect(find.byType(WorkplaceForm), findsNothing);
      await tap(tester, find.text('Retry same request'));
      expect(writes, hasLength(2));
      expect(writes.last.body, writes.first.body);
      expect(writes.first.headers['Idempotency-Key'], isNotEmpty);
      expect(
        writes.last.headers['Idempotency-Key'],
        writes.first.headers['Idempotency-Key'],
      );
      expect(find.text('Mid level to Senior'), findsOneWidget);
      expect(find.text('Review where you want to work.'), findsOneWidget);
    },
  );

  testWidgets(
    'conflict retains submitted workplace separately from current answers',
    (tester) async {
      var writes = 0;
      await open(tester, (r) {
        if (r.method == 'GET') {
          return reply(view(seen: true, version: 1 + writes));
        }
        writes++;
        return http.Response('', 409);
      });
      await tap(tester, find.text('Workplace'));
      final submitted = {
        ...workplace,
        'otherPlaces': ['Brussels'],
      };
      final places = find.byKey(const ValueKey('workplace-other-places'));
      await tester.ensureVisible(places);
      await tester.enterText(places, 'Brussels');
      await tap(tester, find.text('Save workplace'));
      expect(find.textContaining('changed elsewhere'), findsOneWidget);
      expect(find.text('Retry same request'), findsNothing);
      await tap(tester, find.byTooltip('Reload'));
      await tap(tester, find.text('Review submitted workplace'));
      final form = tester.widget<WorkplaceForm>(find.byType(WorkplaceForm));
      expect(form.writable, isFalse);
      expect(form.initial, submitted);
      await tester.pageBack();
      await tester.pumpAndSettle();
      await tap(tester, find.text('Workplace'));
      expect(
        tester.widget<WorkplaceForm>(find.byType(WorkplaceForm)).initial,
        workplace,
      );
      expect(writes, 1);
    },
  );

  testWidgets('stale read after acknowledgement never creates a new request', (
    tester,
  ) async {
    var writes = 0;
    await open(tester, (r) {
      if (r.method == 'GET') return reply(view());
      writes++;
      return http.Response('', 204);
    });
    await tap(tester, find.text('Workplace'));
    expect(writes, 1);
    expect(find.textContaining('Could not confirm'), findsOneWidget);
  });

  test(
    'incomplete, cross-profile and malformed preferences fail closed',
    () async {
      for (final payload in [
        view()..remove('levels'),
        view()..['profileId'] = 'p2',
        view()..['seen'] = null,
        view(levels: {'from': 'any', 'to': 'senior'}),
        view(answers: {...workplace, 'radiusKm': 30}),
        view(
          answers: {
            ...workplace,
            'remoteCountries': ['NL'],
          },
        ),
        view(answers: {...workplace}..remove('relocate')),
      ]) {
        final api = LiveApi(
          server,
          client: MockClient((_) async => reply(payload)),
        );
        await expectLater(
          api.profileTarget(Device(Uri.parse(server), 'token'), 'p1'),
          throwsFormatException,
        );
      }
    },
  );
}
