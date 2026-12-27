part of 'live_api.dart';

typedef PendingProfileTranslation = ({
  String source,
  String copy,
  String language,
});

extension ProfileTranslationBookmarks on Device {
  static const _pendingKey = 'dossier.translation.pending.v1';

  Future<void> rememberPendingTranslation(
    PendingProfileTranslation pending,
  ) async {
    await Device._storage.write(
      key: _pendingKey,
      value: jsonEncode({
        'deviceId': deviceId,
        'origin': origin.origin,
        'source': pending.source,
        'copy': pending.copy,
        'language': pending.language,
      }),
    );
  }

  Future<PendingProfileTranslation?> pendingProfileTranslation() async {
    final raw = await Device._storage.read(key: _pendingKey);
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
      if (!id.hasMatch(source) ||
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

  Future<void> clearPendingTranslation() =>
      Device._storage.delete(key: _pendingKey);
}
