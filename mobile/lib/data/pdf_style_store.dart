import 'dart:convert';

import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import 'live_api.dart';
import 'regeneration_attempt_store.dart' show RegenerationAttemptStoreQueue;

/// A local picker preference. Never persist document text, PDF bytes or tokens.
class PdfStyleStore {
  PdfStyleStore(
    Device device,
    String profile,
    String application,
    DocumentSummary document,
  ) : _key =
          'dossier.pdf.style.v1.${base64UrlEncode(utf8.encode(jsonEncode([device.origin.origin, device.deviceId, profile, application, document.kind.wireName, document.id])))}';

  final String _key;
  static const _storage = FlutterSecureStorage();
  static final _queue = RegenerationAttemptStoreQueue();

  static bool available(Map<String, String> style, PdfStyles catalog) =>
      style.isNotEmpty &&
      style.entries.every(
        (entry) => switch (entry.key) {
          'themeId' => catalog.themes.containsKey(entry.value),
          'headFont' || 'bodyFont' => catalog.fonts.containsKey(entry.value),
          _ => false,
        },
      );

  Future<Map<String, String>?> read(PdfStyles catalog) => _queue.run(() async {
    final raw = await _storage.read(key: _key);
    if (raw == null) return null;
    final value = jsonDecode(raw);
    if (value is! Json || value.values.any((v) => v is! String)) {
      throw const FormatException('Invalid PDF preference.');
    }
    final style = Map<String, String>.from(value);
    // Never silently substitute part of a saved combination.
    return available(style, catalog) ? style : <String, String>{};
  });

  Future<void> save(Map<String, String> style, PdfStyles catalog) {
    if (!available(style, catalog)) {
      throw const FormatException('Invalid PDF preference.');
    }
    final value = jsonEncode(style);
    return _queue.run(() => _storage.write(key: _key, value: value));
  }

  Future<void> forget() => _queue.run(() => _storage.delete(key: _key));
}
