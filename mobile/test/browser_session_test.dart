import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/demo_data.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/design/tokens.dart';
import 'package:vitae_mobile/main.dart';

const origin = 'https://dossier.example';
const scope = 'web_0123456789abcdef0123456789abcdef';

void main() {
  test(
    'web credentials are session-scoped and cannot become a saved device',
    () async {
      final api = LiveApi(
        origin,
        client: MockClient((r) async {
          expect(r.url.origin, origin);
          expect(r.followRedirects, isFalse);
          expect(r.headers.containsKey('Authorization'), isFalse);
          if (r.url.path == '/api/browser/v1/session') {
            return http.Response(jsonEncode({'id': scope}), 200);
          }
          expect(r.headers['X-Vitae-Web-Session'], scope);
          expect(r.method, 'DELETE');
          return http.Response('', 204);
        }),
      );
      addTearDown(api.close);
      final device = await api.browserSession();
      expect(device.token, isEmpty);
      await expectLater(device.save(), throwsStateError);
      await api.revoke(device);
    },
  );

  testWidgets(
    'live web opens the application list and signs out without pairing',
    (tester) async {
      var signedOut = false;
      var revoked = false;
      final client = MockClient((r) async {
        final path = r.url.path;
        if (path == '/api/browser/v1/session') {
          return http.Response(jsonEncode({'id': scope}), 200);
        }
        expect(r.headers['X-Vitae-Web-Session'], scope);
        if (path == '/api/browser/v1/tokens') {
          return http.Response(
            revoked
                ? '{"items":[]}'
                : '{"items":[{"id":"token_1","name":"Tablet","readOnly":true,"expired":false}]}',
            200,
          );
        }
        if (r.method == 'DELETE' && path == '/api/browser/v1/tokens/token_1') {
          revoked = true;
          return http.Response('', 204);
        }
        if (r.method == 'DELETE' && path == '/api/mobile/v1/session') {
          signedOut = true;
          return http.Response('', 204);
        }
        return http.Response(switch (path) {
          '/api/mobile/v1/session' => '{"capabilities":{}}',
          '/api/mobile/v1/profiles' =>
            '{"items":[{"id":"p1","name":"My profile"}]}',
          '/api/mobile/v1/applications' => '{"items":[]}',
          _ => throw StateError('Unexpected request $path'),
        }, 200);
      });
      await tester.pumpWidget(
        DossierApp(
          controller: AppearanceController(),
          repository: DemoRepository(),
          browserOrigin: origin,
          apiFactory: (url) => LiveApi(url, client: client),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('My profile'), findsOneWidget);
      await tester.tap(find.byTooltip('Connected apps'));
      await tester.pumpAndSettle();
      expect(find.text('Tablet'), findsOneWidget);
      await tester.tap(find.text('Revoke'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(revoked, isFalse);
      await tester.tap(find.text('Revoke'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Revoke access'));
      await tester.pumpAndSettle();
      expect(revoked, isTrue);
      expect(find.text('Tablet'), findsNothing);
      await tester.tap(find.text('Close'));
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Sign out'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Sign out'));
      await tester.pumpAndSettle();
      expect(signedOut, isTrue);
      expect(find.text('Sign in to Vitae'), findsOneWidget);
      expect(find.text('Get pairing code'), findsNothing);
      await tester.pumpWidget(const SizedBox.shrink());
    },
  );
}
