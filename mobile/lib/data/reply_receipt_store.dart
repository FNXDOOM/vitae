import 'dart:convert';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'live_api.dart';
import 'regeneration_attempt_store.dart' show RegenerationAttemptStoreQueue;

/// The lookup handle cannot authorize a send. Never store the approval or draft.
class ReplyReceiptStore {
  ReplyReceiptStore(
    Device device,
    String profile,
    String application, {
    bool delivery = false,
  }) : key =
           'dossier.gmail.${delivery ? 'delivery' : 'receipts'}.v1.${base64UrlEncode(utf8.encode(jsonEncode([device.origin.origin, device.deviceId, profile, application])))}';

  final String key;
  static const _storage = FlutterSecureStorage();
  static final _queue = RegenerationAttemptStoreQueue();
  static final _id = RegExp(r'^[a-zA-Z0-9_-]{1,100}$');
  static final _handle = RegExp(r'^[a-f0-9]{64}$');

  Future<Map<String, String>> _read() async {
    final raw = await _storage.read(key: key);
    if (raw == null) return {};
    final records = Map<String, String>.from(jsonDecode(raw) as Json);
    if (records.entries.any(
          (e) => !_id.hasMatch(e.key) || !_handle.hasMatch(e.value),
        ) ||
        records.values.toSet().length != records.length) {
      throw const FormatException('Invalid reply receipts.');
    }
    return records;
  }

  Future<Map<String, String>> read() => _queue.run(_read);

  Future<void> reserve(String emailId, String receipt) => _queue.run(() async {
    final records = await _read();
    if (!_id.hasMatch(emailId) ||
        !_handle.hasMatch(receipt) ||
        records.containsKey(emailId) ||
        records.containsValue(receipt)) {
      throw StateError('Check the previous reply first.');
    }
    records[emailId] = receipt;
    await _storage.write(key: key, value: jsonEncode(records));
    if ((await _read())[emailId] != receipt) {
      throw StateError('Receipt was not saved.');
    }
  });

  Future<void> clear(String emailId, String receipt) => _queue.run(() async {
    final records = await _read();
    if (records[emailId] != receipt) return;
    records.remove(emailId);
    if (records.isEmpty) {
      await _storage.delete(key: key);
    } else {
      await _storage.write(key: key, value: jsonEncode(records));
    }
  });
}
