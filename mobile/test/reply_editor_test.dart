import 'dart:convert';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/data/reply_receipt_store.dart';
import 'package:vitae_mobile/features/reply_editor.dart';
import 'package:vitae_mobile/features/application_delivery.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  setUp(() => FlutterSecureStorage.setMockInitialValues({}));
  testWidgets(
    'status-only devices keep unknown receipts and have no send or draft controls',
    (tester) async {
      const origin = 'https://dossier.example';
      final device = Device(Uri.parse(origin), 'token', deviceId: 'phone');
      final reply = ReplyReceiptStore(device, 'profile', 'app');
      final delivery = ReplyReceiptStore(
        device,
        'profile',
        'app',
        delivery: true,
      );
      await reply.reserve('message', 'a' * 64);
      await delivery.reserve('application', 'b' * 64);
      final reads = <String>[];
      final api = LiveApi(
        origin,
        client: MockClient((request) async {
          expect(request.method, 'GET');
          reads.add(request.url.path);
          return http.Response('{"status":"UNKNOWN"}', 200);
        }),
      );
      addTearDown(api.close);
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Column(
              children: [
                ReplyEditorButton(
                  api: api,
                  device: device,
                  profile: 'profile',
                  application: 'app',
                  current: () => true,
                  canDraft: false,
                  canCheck: true,
                ),
                ApplicationDelivery(
                  api: api,
                  device: device,
                  profile: 'profile',
                  application: 'app',
                  initial: true,
                  current: () => true,
                  refresh: () async {},
                  canSend: false,
                ),
              ],
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      for (final label in [
        'Check reply status',
        'Check application delivery',
      ]) {
        await tester.tap(find.text(label));
        await tester.pumpAndSettle();
      }
      expect(find.text('Draft latest reply'), findsNothing);
      expect(find.text('Review application email'), findsNothing);
      expect(find.text('Review and send'), findsNothing);
      expect(reads, hasLength(2));
      expect(await reply.read(), {'message': 'a' * 64});
      expect(await delivery.read(), {'application': 'b' * 64});
    },
  );
  test('receipt isolation, concurrent reservation and stale cleanup', () async {
    final device = Device(
      Uri.parse('https://dossier.example'),
      'secret',
      deviceId: 'phone',
    );
    final store = ReplyReceiptStore(device, 'profile', 'app');
    final another = ReplyReceiptStore(device, 'profile', 'app');
    final a = 'a' * 64, b = 'b' * 64;
    final first = store.reserve('message', a);
    final duplicate = expectLater(
      another.reserve('message', b),
      throwsStateError,
    );
    await Future.wait([first, duplicate, another.reserve('other', b)]);
    expect(await store.read(), {'message': a, 'other': b});
    for (final isolated in [
      ReplyReceiptStore(device, 'profile', 'app2'),
      ReplyReceiptStore(device, 'profile2', 'app'),
      ReplyReceiptStore(
        Device(device.origin, 'secret', deviceId: 'other'),
        'profile',
        'app',
      ),
      ReplyReceiptStore(
        Device(Uri.parse('https://other.example'), 'secret', deviceId: 'phone'),
        'profile',
        'app',
      ),
    ]) {
      expect(await isolated.read(), isEmpty);
    }
    await store.clear('other', b);
    await store.clear('message', a);
    await another.reserve('message', b);
    await store.clear('message', a);
    expect(await another.read(), {'message': b});
  });

  test('malformed receipt storage cannot be silently overwritten', () async {
    final device = Device(
      Uri.parse('https://dossier.example'),
      'token',
      deviceId: 'phone',
    );
    final store = ReplyReceiptStore(device, 'profile', 'app');
    FlutterSecureStorage.setMockInitialValues({
      store.key: '{"message":"broken"}',
    });
    await expectLater(
      store.reserve('message', 'a' * 64),
      throwsFormatException,
    );
    expect(
      await const FlutterSecureStorage().read(key: store.key),
      '{"message":"broken"}',
    );
  });
  for (final outcome in [
    'cancel',
    'changed',
    'sent',
    'lost',
    'conflict',
    'restart',
    'storage failure',
  ]) {
    testWidgets('Gmail review: $outcome', (tester) async {
      const origin = 'https://dossier.example';
      final revision = 'b' * 64;
      final receipt = 'c' * 64;
      final proof = '1900000000000.${'a' * 64}';
      var current = true;
      final calls = <String>[];
      const base = '/api/mobile/v1/applications/app/gmail';
      final api = LiveApi(
        origin,
        client: MockClient((request) async {
          expect(request.headers['Authorization'], 'Bearer token');
          expect(request.url.queryParameters, {'profileId': 'profile'});
          final path = request.url.path;
          calls.add('${request.method} $path');
          if (path == '$base/draft') {
            return http.Response(
              jsonEncode({
                'draft': {
                  'emailId': 'message',
                  'revision': revision,
                  'from': 'person@example.test',
                  'subject': 'Interview',
                  'body': calls.length > 3 ? 'Newer draft' : 'Tuesday works',
                },
              }),
              200,
            );
          }
          if (path == '$base/reply/$receipt') {
            expect(request.method, 'GET');
            return http.Response(
              outcome == 'restart' && calls.length == 5
                  ? '{"status":"UNKNOWN"}'
                  : '{"status":"SENT"}',
              200,
            );
          }
          expect(path, '$base/reply');
          expect(request.method, 'POST');
          expect(jsonDecode(request.body), {
            'emailId': 'message',
            'revision': revision,
            if (calls.length == 3) 'confirmation': proof,
          });
          if (calls.length == 2) {
            return http.Response(
              jsonEncode({
                'account': 'jane@example.test',
                'to': 'person@example.test',
                'subject': 'Re: Interview',
                'body': 'Tuesday works',
                'confirmation': proof,
                'receipt': receipt,
              }),
              200,
            );
          }
          final store = ReplyReceiptStore(
            Device(Uri.parse(origin), 'token', deviceId: 'phone'),
            'profile',
            'app',
          );
          expect(await store.read(), {'message': receipt});
          return http.Response(
            '{"status":"SENT"}',
            outcome == 'lost' || outcome == 'restart'
                ? 502
                : outcome == 'conflict'
                ? 409
                : 200,
          );
        }),
      );
      addTearDown(api.close);
      Widget app() => MaterialApp(
        home: Scaffold(
          body: ReplyEditorButton(
            api: api,
            device: Device(Uri.parse(origin), 'token', deviceId: 'phone'),
            profile: 'profile',
            application: 'app',
            current: () => current,
            canSend: true,
          ),
        ),
      );
      await tester.pumpWidget(app());
      await tester.pumpAndSettle();
      Future<void> tap(String text) async {
        await tester.tap(find.text(text));
        await tester.pumpAndSettle();
      }

      await tap('Draft latest reply');
      await tap('Review and send');
      expect(find.text('From: jane@example.test'), findsOneWidget);
      expect(find.text('To: person@example.test'), findsOneWidget);
      expect(find.text('Re: Interview'), findsOneWidget);
      expect(calls, hasLength(2));
      if (outcome == 'changed') current = false;
      if (outcome == 'storage failure') {
        final device = Device(Uri.parse(origin), 'token', deviceId: 'phone');
        FlutterSecureStorage.setMockInitialValues({
          ReplyReceiptStore(device, 'profile', 'app').key: 'broken',
        });
      }
      await tap(outcome == 'cancel' ? 'Cancel' : 'Send reply');
      if (outcome == 'storage failure') {
        expect(
          find.textContaining('Could not save the receipt'),
          findsOneWidget,
        );
        expect(calls, hasLength(2));
        return;
      }
      if (outcome == 'cancel' || outcome == 'changed') {
        expect(calls, hasLength(2));
        return;
      }
      expect(calls, hasLength(3));
      expect(find.text('Review and send'), findsNothing);
      if (outcome == 'restart') {
        await tap('Close');
        Future<void> restart() async {
          await tester.pumpWidget(const SizedBox());
          await tester.pumpWidget(app());
          await tester.pumpAndSettle();
        }

        await restart();
        expect(calls, hasLength(3));
        await tap('Draft latest reply');
        expect(find.text('Newer draft'), findsOneWidget);
        expect(find.textContaining('An earlier reply'), findsOneWidget);
        expect(find.text('Review and send'), findsNothing);
        await tap('Close');
        await tap('Check reply status');
        expect(calls.last, 'GET $base/reply/$receipt');
        expect(find.textContaining('Delivery unconfirmed'), findsOneWidget);
        await restart();
        expect(calls, hasLength(5));
        await tap('Check reply status');
        expect(find.textContaining('Gmail accepted'), findsOneWidget);
        await restart();
        expect(find.text('Check reply status'), findsNothing);
        expect(calls, hasLength(6));
        expect(calls.where((call) => call.startsWith('POST')), hasLength(2));
        return;
      }
      if (outcome == 'conflict') {
        expect(find.textContaining('no longer valid'), findsOneWidget);
        return;
      }
      if (outcome == 'lost') {
        expect(find.textContaining('Delivery unconfirmed'), findsOneWidget);
        await tap('Check status');
        expect(calls.last, 'GET $base/reply/$receipt');
        expect(calls, hasLength(4));
      }
      expect(find.text('Reply sent'), findsOneWidget);
    });
  }
  for (final conflict in [false, true]) {
    testWidgets(
      'opens and edits a reply without sending (conflict: $conflict)',
      (tester) async {
        const origin = 'https://dossier.example';
        final device = Device(Uri.parse(origin), 'token');
        final revision = 'b' * 64;
        var writes = 0;
        final api = LiveApi(
          origin,
          client: MockClient((request) async {
            expect(
              request.url.path,
              '/api/mobile/v1/applications/app/gmail/draft',
            );
            expect(request.url.queryParameters, {'profileId': 'profile'});
            expect(request.headers['Authorization'], 'Bearer token');
            if (request.method == 'GET') {
              return http.Response(
                jsonEncode({
                  'draft': {
                    'emailId': 'message',
                    'from': 'person@example.test',
                    'subject': 'Interview',
                    'revision': revision,
                    'body': 'Earlier draft',
                  },
                }),
                200,
              );
            }
            writes++;
            expect(request.method, 'POST');
            expect(jsonDecode(request.body), {
              'emailId': 'message',
              'revision': revision,
              'body': 'Tuesday works',
            });
            return http.Response('{"applied":true}', conflict ? 409 : 200);
          }),
        );
        addTearDown(api.close);
        await tester.pumpWidget(
          MaterialApp(
            home: Scaffold(
              body: ReplyEditorButton(
                api: api,
                device: device,
                profile: 'profile',
                application: 'app',
                current: () => true,
              ),
            ),
          ),
        );
        await tester.tap(find.text('Draft latest reply'));
        await tester.pumpAndSettle();
        expect(writes, 0);
        expect(find.text('Review and send'), findsNothing);
        expect(find.text('Earlier draft'), findsOneWidget);
        await tester.enterText(find.byType(TextFormField), 'Tuesday works');
        await tester.pump();
        String? copied;
        tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
          SystemChannels.platform,
          (call) async {
            if (call.method == 'Clipboard.setData') {
              copied = call.arguments['text'];
            }
            return null;
          },
        );
        await tester.tap(find.text('Copy reply'));
        await tester.pumpAndSettle();
        expect(copied, 'Tuesday works');
        expect(writes, 0);
        tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
          SystemChannels.platform,
          null,
        );
        await tester.tap(find.text('Save draft'));
        await tester.pumpAndSettle();
        expect(writes, 1);
        if (conflict) {
          expect(find.text('Tuesday works'), findsOneWidget);
          expect(find.textContaining('This reply changed'), findsOneWidget);
          await tester.tap(find.text('Close'));
          await tester.pumpAndSettle();
          await tester.tap(find.text('Discard'));
          await tester.pumpAndSettle();
          expect(writes, 1);
        }
        expect(find.byType(TextFormField), findsNothing);
      },
    );
  }
}
