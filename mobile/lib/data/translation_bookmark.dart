part of 'live_api.dart';

typedef PendingProfileTranslation = ({
  String source,
  String copy,
  String language,
});

extension ProfileTranslationBookmarks on Device {
  static const _pendingKey = 'dossier.translation.pending.v1';

  String _translationKey(String source) {
    final scope = jsonEncode([origin.origin, deviceId, source]);
    return 'dossier.translation.v2.${sha256.convert(utf8.encode(scope))}';
  }

  Future<void> saveTranslationRequest(String source, Json body, String key) =>
      Device._storage.write(
        key: _translationKey(source),
        value: jsonEncode({'body': body, 'key': key}),
      );

  Future<({Json body, String key})?> translationRequest(String source) async {
    final raw = await Device._storage.read(key: _translationKey(source));
    if (raw == null) return null;
    final data = jsonDecode(raw) as Json;
    if (data.containsKey('copy')) return null;
    final body = data['body'] as Json;
    final key = data['key'] as String;
    if (!RegExp(r'^[a-zA-Z0-9_-]{32}$').hasMatch(key) ||
        body.length != 4 ||
        body['action'] != 'TRANSLATE' ||
        body['name'] is! String ||
        body['language'] is! String ||
        body['revision'] is! String) {
      throw const FormatException('Invalid saved translation request.');
    }
    return (body: body, key: key);
  }

  Future<void> rememberPendingTranslation(
    PendingProfileTranslation pending,
  ) async {
    await Device._storage.write(
      key: _translationKey(pending.source),
      value: jsonEncode({
        'deviceId': deviceId,
        'origin': origin.origin,
        'source': pending.source,
        'copy': pending.copy,
        'language': pending.language,
      }),
    );
  }

  Future<PendingProfileTranslation?> pendingProfileTranslation(
    String profile,
  ) async {
    final raw =
        await Device._storage.read(key: _translationKey(profile)) ??
        await Device._storage.read(key: _pendingKey);
    if (raw == null) return null;
    try {
      final data = jsonDecode(raw);
      if (data is! Json ||
          data['deviceId'] != deviceId ||
          data['origin'] != origin.origin ||
          data['source'] is! String ||
          data['copy'] is! String ||
          data['language'] is! String) {
        return null;
      }
      final source = data['source'] as String,
          copy = data['copy'] as String,
          language = data['language'] as String;
      final id = RegExp(r'^[a-zA-Z0-9_-]{1,100}$');
      if (source != profile ||
          source == copy ||
          !id.hasMatch(source) ||
          !id.hasMatch(copy) ||
          language.trim().isEmpty ||
          language.length > 40) {
        return null;
      }
      return (source: source, copy: copy, language: language);
    } catch (_) {
      return null;
    }
  }

  Future<void> clearPendingTranslation(String source) async {
    await Device._storage.delete(key: _translationKey(source));
    if (await pendingProfileTranslation(source) != null) {
      await Device._storage.delete(key: _pendingKey);
    }
  }
}
