import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/data/search_receipt_store.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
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
