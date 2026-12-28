import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/theme_library.dart';

const origin = 'https://vitae.example';
final device = Device(Uri.parse(origin), 'token', deviceId: 'original');
Json style() => {
  'id': 'custom',
  'name': 'Quiet green',
  'builtIn': false,
  'accent': '#117744',
  'highlight': '',
  'word': '',
  'headFont': 'GEIST',
  'bodyFont': 'GEIST',
  for (final item in themeOptions.entries) item.key: item.value.first,
  for (final flag in themeFlags.keys) flag: false,
};
Json library() => {
  'profileId': 'p1',
  'revision': 'a' * 64,
  'baseId': 'custom',
  'themes': [style()],
  'fonts': [
    {'id': 'GEIST', 'name': 'Geist'},
  ],
};

void main() {
  test(
    'theme files round trip without local identifiers and have safe names',
    () async {
      final bytes = themeFileBytes(style());
      final raw = await readThemeFile(
        Stream.fromIterable([bytes.sublist(0, 10), bytes.sublist(10)]),
      );
      expect(jsonDecode(raw), {
        'format': 'dossier-theme',
        'version': 4,
        'theme': themeLook(style()),
      });
      expect(themeFileName('Quiet / green'), 'Quiet green.dossier-theme.json');
      expect(themeFileName('CON'), 'Theme.dossier-theme.json');
      expect(themeFileName('../folder'), 'Theme.dossier-theme.json');
      for (final bad in [
        Uint8List(16385),
        utf8.encode('{}'),
        utf8.encode(
          jsonEncode({
            'format': 'dossier-theme',
            'version': 4,
            'theme': style(),
          }),
        ),
      ]) {
        await expectLater(
          readThemeFile(Stream.value(bad)),
          throwsFormatException,
        );
      }
    },
  );
  test(
    'theme library refuses wrong scope, duplicate ids and unknown styles',
    () async {
      for (final data in [
        library()..['profileId'] = 'p2',
        library()..['themes'] = [style(), style()],
        library()..['themes'] = [style()..['layout'] = 'MISSING'],
        library()..['themes'] = [style()..['bodyFont'] = 'MISSING'],
        library()..['themes'] = [style()..['accent'] = 'red'],
      ]) {
        final api = LiveApi(
          origin,
          client: MockClient((_) async => http.Response(jsonEncode(data), 200)),
        );
        await expectLater(api.themes(device, 'p1'), throwsFormatException);
      }
    },
  );
  for (final scenario in [
    'read only',
    'retry',
    'stale',
    'lost scope',
    'delete',
    'built in',
    'invalid color',
  ]) {
    testWidgets('theme library: $scenario', (tester) async {
      final state = library();
      if (scenario == 'built in') {
        state['themes'][0]['builtIn'] = true;
      }
      var active = true;
      final writes = <http.Request>[];
      final api = LiveApi(
        origin,
        client: MockClient((r) async {
          expect(r.url.path, '/api/mobile/v1/profile/themes');
          expect(r.url.queryParameters, {'profileId': 'p1'});
          if (r.method == 'GET') {
            return http.Response(jsonEncode(state), 200);
          }
          writes.add(r);
          if (writes.length == 1 && scenario == 'retry') {
            return http.Response('', 503);
          }
          if (writes.length == 1 && scenario == 'stale') {
            state['revision'] = 'b' * 64;
            state['themes'][0]['name'] = 'Changed elsewhere';
            return http.Response('', 409);
          }
          return http.Response('', 204);
        }),
      );
      await tester.pumpWidget(
        MaterialApp(
          home: ThemeLibraryScreen(
            api: api,
            device: device,
            profile: 'p1',
            name: 'Studio',
            writable: scenario != 'read only',
            current: () => active,
          ),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(String label) async {
        final f = find.text(label);
        await tester.ensureVisible(f);
        await tester.pumpAndSettle();
        await tester.tap(f);
        await tester.pumpAndSettle();
      }

      expect(find.text('Export theme'), findsOneWidget);
      if (scenario == 'read only') {
        expect(find.text('Import theme'), findsNothing);
        expect(find.text('Save as new theme'), findsNothing);
        expect(
          tester.widget<TextField>(find.byType(TextField).first).readOnly,
          isTrue,
        );
        return;
      }
      if (scenario == 'built in') {
        expect(find.text('Delete theme'), findsNothing);
        await tap('Duplicate theme');
        expect(jsonDecode(writes.single.body), {
          'action': 'DUPLICATE',
          'id': 'custom',
          'revision': 'a' * 64,
        });
        return;
      }
      if (scenario == 'delete') {
        await tap('Delete theme');
        await tap('Cancel');
        expect(writes, isEmpty);
        await tap('Delete theme');
        await tap('Delete for everyone');
        expect(jsonDecode(writes.single.body), {
          'action': 'DELETE',
          'id': 'custom',
          'revision': 'a' * 64,
          'confirmShared': true,
        });
        return;
      }
      if (scenario == 'invalid color') {
        await tester.enterText(find.byType(TextFormField).at(1), 'bad');
        await tester.pumpAndSettle();
        expect(
          tester
              .widget<FilledButton>(
                find.widgetWithText(FilledButton, 'Update shared theme'),
              )
              .onPressed,
          isNull,
        );
        return;
      }
      await tester.enterText(find.byType(TextFormField).first, 'New look');
      await tester.pumpAndSettle();
      await tap('Update shared theme');
      expect(writes, isEmpty);
      if (scenario == 'lost scope') {
        active = false;
      }
      await tap('Update for everyone');
      if (!active) {
        expect(writes, isEmpty);
        return;
      }
      final body = jsonDecode(writes.single.body);
      expect(body['confirmShared'], true);
      expect(body['theme']['name'], 'New look');
      expect(body['theme'].containsKey('builtIn'), isFalse);
      if (scenario == 'retry') {
        await tap('Retry same change');
        expect(writes, hasLength(2));
        expect(writes.first.body, writes.last.body);
        expect(writes.first.headers['idempotency-key'], hasLength(64));
        expect(
          writes.first.headers['idempotency-key'],
          writes.last.headers['idempotency-key'],
        );
      } else {
        await tap('Reload library');
        expect(find.text('Update shared theme'), findsNothing);
        expect(writes, hasLength(1));
        await tap('Save as new theme');
        expect(jsonDecode(writes.last.body), {
          'action': 'CREATE',
          'revision': 'b' * 64,
          'theme': body['theme'],
        });
      }
    });
  }
}
