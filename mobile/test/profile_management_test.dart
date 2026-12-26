import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';

import 'live_screen_regeneration_test.dart' show liveApp, reply, server;

class _Profiles {
  final names = {'p1': 'Studio', 'p2': 'Design'};
  final writes = <http.Request>[];
  final selections = <String>[];
  int reads = 0;
  bool enabled = true, writer = true, deletion = true;
  bool failRefresh = false, badScope = false;
  int firstStatus = 200;

  LiveApi api(String host) => LiveApi(
    host,
    client: MockClient((r) async {
      final profile = r.url.queryParameters['profileId'];
      switch (r.url.path.split('/').last) {
        case 'session':
          return reply({
            'capabilities': {
              if (enabled) 'profiles.manage.read': true,
              'profiles.manage.change': writer,
              'profiles.manage.delete': deletion,
            },
          });
        case 'profiles':
          if (failRefresh && writes.isNotEmpty) {
            failRefresh = false;
            return reply({}, 502);
          }
          return reply({
            'items': [
              for (final e in names.entries) {'id': e.key, 'name': e.value},
            ],
          });
        case 'applications':
          selections.add(profile!);
          return reply({'items': [], 'nextCursor': null});
        case 'manage':
          expect(r.url.path, '/api/mobile/v1/profiles/manage');
          expect(r.headers['Authorization'], 'Bearer token');
          expect(r.url.queryParameters, {'profileId': selections.last});
          if (r.method == 'GET') {
            reads++;
            return reply({
              'profileId': badScope ? 'other' : profile,
              'revision': '$reads' * 64,
              'name': names[profile],
              'applications': 4,
              'searches': 2,
              'canDelete': names.length > 1,
              'fallbackName': names.length == 1 ? '' : 'Design',
            });
          }
          expect(r.method, 'POST');
          expect(r.headers['Idempotency-Key'], isNotEmpty);
          writes.add(r);
          final change = jsonDecode(r.body) as Json;
          expect(change['revision'], '$reads' * 64);
          if (writes.length == 1 && firstStatus == 409) return reply({}, 409);
          final selected = switch (change['action']) {
            'RENAME' => profile!,
            'DELETE' => 'p2',
            _ => 'p3',
          };
          if (change['action'] == 'DELETE') {
            names.remove(profile);
          } else {
            names[selected] = change['name'];
          }
          if (writes.length == 1 && firstStatus != 200) {
            return reply({}, firstStatus);
          }
          return reply({'profileId': selected});
        default:
          throw StateError('Unexpected request: ${r.url}');
      }
    }),
  );
}

Future<void> tap(WidgetTester tester, Finder target) async {
  await tester.ensureVisible(target.last);
  await tester.pumpAndSettle();
  await tester.tap(target.last);
  await tester.pumpAndSettle();
}

Future<_Profiles> _open(WidgetTester tester, [_Profiles? fixture]) async {
  final state = fixture ?? _Profiles();
  await tester.binding.setSurfaceSize(const Size(360, 780));
  addTearDown(() => tester.binding.setSurfaceSize(null));
  FlutterSecureStorage.setMockInitialValues({
    'dossier.device.v1': jsonEncode({
      'origin': server,
      'token': 'token',
      'deviceId': 'phone',
    }),
  });
  addTearDown(() => FlutterSecureStorage.setMockInitialValues({}));
  await tester.pumpWidget(liveApp(state.api));
  await tester.pumpAndSettle();
  if (state.enabled) {
    await tap(tester, find.byTooltip('Profile sections'));
    await tap(tester, find.text('Manage profiles'));
  }
  return state;
}

void main() {
  final name = find.byKey(const ValueKey('profile-dialog-name'));
  final submit = find.byKey(const ValueKey('profile-dialog-confirm'));

  testWidgets('legacy sessions never request management details', (
    tester,
  ) async {
    final state = await _open(tester, _Profiles()..enabled = false);
    expect(find.byTooltip('Profile sections'), findsNothing);
    expect(state.reads, 0);
  });

  testWidgets('reader sees impact counts without write controls', (
    tester,
  ) async {
    final state = await _open(tester, _Profiles()..writer = false);
    expect(find.textContaining('Applications: 4'), findsOneWidget);
    for (final action in ['Create', 'Copy', 'Rename', 'Delete']) {
      expect(find.text('$action profile'), findsNothing);
    }
    expect(state.writes, isEmpty);
  });

  testWidgets('missing deletion grant and conflict require a fresh review', (
    tester,
  ) async {
    final state = await _open(
      tester,
      _Profiles()
        ..deletion = false
        ..firstStatus = 409,
    );
    expect(find.text('Delete profile'), findsNothing);
    await tap(tester, find.text('Rename profile'));
    await tester.enterText(name, 'Product');
    await tap(tester, submit);
    expect(find.text('Retry same request'), findsNothing);
    await tap(tester, find.text('Reload profile'));
    expect(state.reads, 2);
    expect(state.writes, hasLength(1));
    expect(find.text('Studio'), findsOneWidget);
  });

  testWidgets('wrong profile response and last profile both prevent deletion', (
    tester,
  ) async {
    final state = await _open(tester, _Profiles()..badScope = true);
    expect(find.text('Delete profile'), findsNothing);
    expect(find.text('Copy profile'), findsNothing);
    state.badScope = false;
    state.names.remove('p2');
    await tap(tester, find.text('Reload profile'));
    expect(find.textContaining('your only profile'), findsOneWidget);
    expect(find.text('Delete profile'), findsNothing);
    expect(state.writes, isEmpty);
  });

  testWidgets(
    'lost copy response retries the exact request and restores selection',
    (tester) async {
      final state = await _open(tester, _Profiles()..firstStatus = 502);
      await tap(tester, find.text('Copy profile'));
      await tester.enterText(name, '  Research  ');
      await tap(tester, submit);
      expect(find.text('Copy profile'), findsNothing);
      await tap(tester, find.text('Retry same request'));
      expect(state.writes, hasLength(2));
      expect(state.writes.first.body, state.writes.last.body);
      expect(
        state.writes.first.headers['Idempotency-Key'],
        state.writes.last.headers['Idempotency-Key'],
      );
      expect(jsonDecode(state.writes.last.body), {
        'action': 'COPY',
        'name': 'Research',
        'revision': '1' * 64,
      });
      expect(state.selections, ['p1', 'p3']);
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pumpWidget(liveApp(state.api));
      await tester.pumpAndSettle();
      expect(state.selections, ['p1', 'p3', 'p3']);
      expect(
        await Device(
          Uri.parse(server),
          'token',
          deviceId: 'second',
        ).selectedProfile(),
        isNull,
      );
    },
  );

  testWidgets('failed refresh after creation retries reads only', (
    tester,
  ) async {
    final state = await _open(tester, _Profiles()..failRefresh = true);
    await tap(tester, find.text('Create profile'));
    await tester.enterText(name, 'Engineering');
    await tap(tester, find.byKey(const ValueKey('profile-dialog-from')));
    await tap(tester, find.text('Mid level'));
    await tap(tester, find.byKey(const ValueKey('profile-dialog-to')));
    await tap(tester, find.text('Senior'));
    await tap(tester, submit);
    await tap(tester, find.text('Retry'));
    expect(state.selections, ['p1', 'p3']);
    expect(jsonDecode(state.writes.single.body), {
      'action': 'CREATE',
      'name': 'Engineering',
      'revision': '1' * 64,
      'levels': {'from': 'mid', 'to': 'senior'},
    });
  });

  testWidgets('explicit deletion selects the returned survivor', (
    tester,
  ) async {
    final state = await _open(tester);
    await tap(tester, find.text('Delete profile'));
    expect(state.writes, isEmpty);
    await tap(
      tester,
      find.byKey(const ValueKey('profile-dialog-delete-confirmation')),
    );
    await tap(tester, submit);
    expect(jsonDecode(state.writes.single.body), {
      'action': 'DELETE',
      'confirm': true,
      'revision': '1' * 64,
    });
    expect(state.selections, ['p1', 'p2']);
  });
}
