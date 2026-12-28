import 'dart:convert';

import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/data/search_receipt_store.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  final origin = Uri.parse('https://vitae.example');
  final device = Device(origin, 'token', deviceId: 'one');
  final storageKey =
      'vitae.search.v1.${base64UrlEncode(utf8.encode(jsonEncode([origin.origin, 'one', 'p'])))}';
  test(
    'reject malformed pending searches without overwriting the recovery record',
    () async {
      final key = draftKey();
      final store = SearchReceiptStore(device, 'p');
      final body = {
        'country': 'de',
        'keywords': 'Editor',
        'place': '',
        'remoteOnly': false,
      };
      for (final invalid in [
        'pending [',
        'pending ${jsonEncode([
          key,
          {'previousRequestKey': key},
        ])}',
        'pending ${jsonEncode([
          key,
          {...body, 'keywords': 'a\nb'},
        ])}',
        'pending ${jsonEncode([
          key,
          {...body, 'place': 'a\u0000b'},
        ])}',
        'pending ${jsonEncode([
          key,
          {...body, 'remoteOnly': 'true'},
        ])}',
        'pending ["$key",{"country":"pl","country":"de","keywords":"Editor","place":"","remoteOnly":false}]',
      ]) {
        FlutterSecureStorage.setMockInitialValues({storageKey: invalid});
        await expectLater(store.latest(), throwsFormatException);
        await expectLater(
          store.save(draftKey(), previous: null),
          throwsFormatException,
        );
        expect(
          await const FlutterSecureStorage().read(key: storageKey),
          invalid,
        );
      }
    },
  );
  test(
    'a stale acknowledgement cannot consume a replaced pending body',
    () async {
      final key = draftKey();
      final store = SearchReceiptStore(device, 'p');
      final body = {
        'country': 'de',
        'keywords': 'Editor',
        'place': '',
        'remoteOnly': false,
      };
      FlutterSecureStorage.setMockInitialValues({});
      await store.save(key, previous: null, pending: body);
      await expectLater(store.save(key, previous: key), throwsStateError);
      final changed = {...body, 'country': 'fr'};
      await expectLater(store.verifyPending(key, changed), throwsStateError);
      await expectLater(
        store.confirm(key, expected: changed),
        throwsStateError,
      );
      await store.verifyPending(key, body);
      await store.confirm(key);
      await expectLater(
        store.save(key, previous: key, pending: body),
        throwsStateError,
      );
    },
  );
  test(
    'pending pages survive renewal and cannot be silently replaced',
    () async {
      FlutterSecureStorage.setMockInitialValues({});
      final origin = Uri.parse('https://vitae.example');
      final store = SearchReceiptStore(
        Device(origin, 'a', deviceId: 'one'),
        'profile',
      );
      final first = draftKey(), next = draftKey();
      final body = {
        'keywords': 'Books',
        'country': 'de',
        'remoteOnly': false,
        'place': '',
      };
      await store.save(first, previous: null, pending: body);
      expect((await store.latest())?.pending, body);
      await expectLater(store.save(next, previous: first), throwsStateError);
      await store.confirm(first);
      expect((await store.latest())?.pending, isNull);
      await expectLater(
        store.save(
          next,
          previous: first,
          pending: {'previousRequestKey': draftKey()},
        ),
        throwsStateError,
      );
      await store.save(
        next,
        previous: first,
        pending: {'previousRequestKey': first},
      );
      final reopened = SearchReceiptStore(
        Device(origin, 'b', deviceId: 'one'),
        'profile',
      );
      await reopened.confirm(first);
      expect((await reopened.latest())?.pending, {'previousRequestKey': first});
      expect(await reopened.read(), next);
      await reopened.confirm(next);
      expect((await reopened.latest())?.pending, isNull);
    },
  );
  test(
    'last search stays with the pairing and rejects stale replacements',
    () async {
      FlutterSecureStorage.setMockInitialValues({});
      final origin = Uri.parse('https://vitae.example');
      final device = Device(origin, 'token', deviceId: 'one');
      final store = SearchReceiptStore(device, 'profile');
      final first = draftKey(), second = draftKey();
      await store.save(first, previous: null);
      final reopened = SearchReceiptStore(
        Device(origin, 'renewed', deviceId: 'one'),
        'profile',
      );
      expect(await reopened.read(), first);
      expect(await SearchReceiptStore(device, 'other').read(), isNull);
      expect(
        await SearchReceiptStore(
          Device(origin, 'token', deviceId: 'two'),
          'profile',
        ).read(),
        isNull,
      );
      expect(
        await SearchReceiptStore(
          Device(Uri.parse('https://other.example'), 'token', deviceId: 'one'),
          'profile',
        ).read(),
        isNull,
      );
      await reopened.save(second, previous: first);
      await expectLater(
        store.save(draftKey(), previous: first),
        throwsStateError,
      );
      await expectLater(
        store.save('invalid', previous: second),
        throwsStateError,
      );
      expect(await store.read(), second);
    },
  );
}
