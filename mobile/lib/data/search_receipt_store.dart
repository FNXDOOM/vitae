import 'dart:convert';

import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import 'live_api.dart';
import 'regeneration_attempt_store.dart' show RegenerationAttemptStoreQueue;

typedef SearchReceipt = ({String key, Json? pending});

/// Keep exact unacknowledged requests only until status or a response confirms
/// acceptance. Acknowledged searches use the original handle-only format.
class SearchReceiptStore {
  SearchReceiptStore(Device device, String profile)
    : _key =
          'vitae.search.v1.${base64UrlEncode(utf8.encode(jsonEncode([device.origin.origin, device.deviceId, profile])))}';

  final String _key;
  static const _storage = FlutterSecureStorage();
  static final _queue = RegenerationAttemptStoreQueue();
  static final _handle = RegExp(r'^[!-~]{16,128}$');
  static bool validText(String text) =>
      text.length <= 200 && !text.contains(RegExp(r'[\x00\r\n]'));

  static bool _valid(Json query, String key) {
    if (query.length == 1 && query['previousRequestKey'] is String) {
      final previous = query['previousRequestKey'] as String;
      return previous != key && _handle.hasMatch(previous);
    }
    return query.length == 4 &&
        query['keywords'] is String &&
        validText(query['keywords'] as String) &&
        (query['keywords'] as String).trim().isNotEmpty &&
        query['country'] is String &&
        RegExp(r'^[a-z]{2}$').hasMatch(query['country'] as String) &&
        query['place'] is String &&
        validText(query['place'] as String) &&
        query['remoteOnly'] is bool;
  }

  Future<SearchReceipt?> _read() async {
    final value = await _storage.read(key: _key);
    if (value == null) return null;
    if (_handle.hasMatch(value)) return (key: value, pending: null);
    // The space distinguishes this envelope from every legacy printable key.
    if (value.startsWith('pending ') && value.length <= 4096) {
      final record = jsonDecode(value.substring(8));
      if (record case [String key, Json query]) {
        if (_handle.hasMatch(key) &&
            _valid(query, key) &&
            value == 'pending ${jsonEncode(record)}') {
          return (key: key, pending: Map<String, dynamic>.unmodifiable(query));
        }
      }
    }
    throw const FormatException('Invalid search receipt.');
  }

  Future<SearchReceipt?> latest() => _queue.run(_read);
  Future<String?> read() async => (await latest())?.key;

  Future<void> save(String key, {required String? previous, Json? pending}) {
    final snapshot = pending == null
        ? null
        : Map<String, dynamic>.unmodifiable(pending);
    return _queue.run(() async {
      final current = await _read();
      if (!_handle.hasMatch(key) ||
          key == previous ||
          current?.key != previous ||
          current?.pending != null ||
          snapshot != null &&
              (!_valid(snapshot, key) ||
                  snapshot.containsKey('previousRequestKey') &&
                      snapshot['previousRequestKey'] != previous)) {
        throw StateError('Search receipt changed.');
      }
      final value = snapshot == null
          ? key
          : 'pending ${jsonEncode([key, snapshot])}';
      await _storage.write(key: _key, value: value);
      if (await _storage.read(key: _key) != value) {
        throw StateError('Could not save search receipt.');
      }
    });
  }

  Future<void> verifyPending(String key, Json expected) => _queue.run(() async {
    final current = await _read();
    if (current?.key != key ||
        jsonEncode(current?.pending) != jsonEncode(expected)) {
      throw StateError('Search receipt changed.');
    }
  });

  Future<void> confirm(String key, {Json? expected}) => _queue.run(() async {
    final current = await _read();
    if (current?.key == key && current?.pending != null) {
      if (expected != null &&
          jsonEncode(current?.pending) != jsonEncode(expected)) {
        throw StateError('Search receipt changed.');
      }
      await _storage.write(key: _key, value: key);
      if (await _storage.read(key: _key) != key) {
        throw StateError('Could not confirm search receipt.');
      }
    }
  });
}
