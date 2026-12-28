import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/portal_search.dart';

void main() {
  for (final scenario in [
    'pages disabled',
    'write failed',
    'expired session',
    'offline',
  ]) {
    testWidgets('pending page: $scenario never resends', (tester) async {
      final calls = <Json?>[];
      final handle = draftKey();
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: PortalSearch(
              previous: handle,
              pending: {'previousRequestKey': draftKey()},
              pages: scenario != 'pages disabled',
              request: (key, query) async {
                expect(key, handle);
                calls.add(query);
                if (scenario == 'write failed') {
                  throw const SearchReceiptNotUpdated();
                }
                throw LiveError('Unavailable', switch (scenario) {
                  'expired session' => 401,
                  'offline' => 503,
                  _ => 404,
                });
              },
            ),
          ),
        ),
      );
      expect(find.text('Start search'), findsNothing);
      await tester.tap(find.text('Check last search'));
      await tester.pumpAndSettle();
      expect(calls, [null]);
      expect(find.text('Retry same request'), findsNothing);
      expect(find.text('Load next page'), findsNothing);
      if (scenario == 'offline') {
        await tester.tap(find.text('Check status'));
        await tester.pumpAndSettle();
        expect(calls, [null, null]);
      } else {
        expect(find.text('Check status'), findsNothing);
      }
      if (scenario == 'write failed') {
        expect(find.textContaining('secure storage'), findsOneWidget);
      }
      if (scenario == 'pages disabled') {
        expect(find.textContaining('still on this device'), findsOneWidget);
      }
    });
  }
}
