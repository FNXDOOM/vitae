import 'dart:convert';

import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import 'live_api.dart';
import 'regeneration_attempt_store.dart' show RegenerationAttemptStoreQueue;

/// Keep only the most recent portal search handle for this pairing and profile.
class SearchReceiptStore {
  SearchReceiptStore(Device device, String profile)
    : _key =
          'vitae.search.v1.${base64UrlEncode(utf8.encode(jsonEncode([device.origin.origin, device.deviceId, profile])))}';

  final String _key;
  static const _storage = FlutterSecureStorage();
  static final _queue = RegenerationAttemptStoreQueue();
  static final _handle = RegExp(r'^[!-~]{16,128}$');

  Future<String?> _read() async {
    final value = await _storage.read(key: _key);
    if (value != null && !_handle.hasMatch(value)) {
      throw const FormatException('Invalid search receipt.');
    }
    return value;
  }

  Future<String?> read() => _queue.run(_read);

  Future<void> save(String key, {required String? previous}) =>
      _queue.run(() async {
        if (!_handle.hasMatch(key) || await _read() != previous) {
          throw StateError('Search receipt changed.');
        }
        await _storage.write(key: _key, value: key);
        if (await _read() != key) {
          throw StateError('Could not save search receipt.');
        }
      });
}
