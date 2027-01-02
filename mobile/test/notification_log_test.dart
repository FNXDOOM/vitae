import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/notification_log.dart';

void main() {
  testWidgets('delivery log is scoped, redacted, read only and reloadable', (
    tester,
  ) async {
    const scope = 'web_0123456789abcdef0123456789abcdef';
    final entry = <String, dynamic>{
      'channel': 'Fixture alerts',
      'event': 'Send a test',
      'attempts': 4,
      'status': 'FAILED',
      'at': '2026-03-10T08:30:00Z',
    };
    var items = <Json>[entry];
    var calls = 0;
    final api = LiveApi(
      'https://vitae.example',
      client: MockClient((r) async {
        if (r.url.path == '/api/browser/v1/session') {
          return http.Response(jsonEncode({'id': scope}), 200);
        }
        expect(r.url.path, '/api/browser/v1/notification-log');
        expect(r.method, 'GET');
        expect(r.headers['X-Vitae-Web-Session'], scope);
        expect(r.headers.containsKey('Authorization'), isFalse);
        calls++;
        return http.Response(jsonEncode({'items': items}), 200);
      }),
    );
    addTearDown(api.close);
    final device = await api.browserSession();
    await tester.pumpWidget(
      MaterialApp(
        home: NotificationLogScreen(api: api, device: device),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Send a test'), findsOneWidget);
    expect(
      find.textContaining('Fixture alerts · Failed · 4 attempts'),
      findsOneWidget,
    );
    Future<void> refresh() async {
      await tester.tap(find.byTooltip('Reload delivery log'));
      await tester.pumpAndSettle();
    }

    items = [
      entry,
      {...entry, 'error': 'PRIVATE'},
    ];
    await refresh();
    expect(find.textContaining('PRIVATE'), findsNothing);
    expect(find.text('Send a test'), findsNothing);
    expect(find.text('Could not read the delivery log.'), findsOneWidget);
    items = [
      {...entry, 'status': 'UNKNOWN'},
    ];
    await refresh();
    expect(
      find.textContaining('Unconfirmed — check the receiver before resending'),
      findsOneWidget,
    );
    items = [];
    await refresh();
    expect(find.text('No notification deliveries recorded.'), findsOneWidget);
    expect(calls, 4);
  });
}
