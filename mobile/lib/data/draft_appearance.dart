part of 'live_api.dart';

typedef DraftAppearance = ({
  String revision,
  Map<String, String> themes,
  bool resume,
  Map<String, String> values,
});

extension LiveDraftAppearance on LiveApi {
  Future<DraftAppearance> draftAppearance(
    Device device,
    String profile,
    String app,
  ) async {
    final data = await _request(
      'GET',
      'applications/${Uri.encodeComponent(app)}/draft-appearance',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, const {
      'applicationId',
      'profileId',
      'revision',
      'themes',
      'themeId',
      'mixed',
      'resume',
      'layout',
      'photo',
    });
    final revision = _requiredProjectionString(data, 'revision');
    final themes = _pdfChoices(data['themes']);
    final theme = data['themeId'] as String;
    if (data['applicationId'] != app ||
        data['profileId'] != profile ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        data['mixed'] is! bool ||
        data['resume'] is! bool ||
        theme.isNotEmpty &&
            (data['mixed'] == true || !themes.containsKey(theme)) ||
        data['mixed'] == true && data['resume'] != true ||
        !const {'DEFAULT', 'THEME', 'SINGLE'}.contains(data['layout']) ||
        !const {'DEFAULT', 'SHOW', 'HIDE'}.contains(data['photo'])) {
      throw const FormatException('Invalid draft appearance.');
    }
    return (
      revision: revision,
      themes: themes,
      resume: data['resume'] as bool,
      values: {
        'themeId': data['mixed'] == true ? ':mixed' : theme,
        'layout': data['layout'] as String,
        'photo': data['photo'] as String,
      },
    );
  }

  Future<void> saveDraftAppearance(
    Device device,
    String profile,
    String app,
    Json body,
  ) => _saveDraftPreference(device, profile, app, 'draft-appearance', body);

  Future<void> _saveDraftPreference(
    Device device,
    String profile,
    String app,
    String operation,
    Json body,
  ) async {
    final scope = jsonEncode([
      '$operation-v1',
      device.origin.origin,
      device.deviceId,
      profile,
      app,
      body,
    ]);
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(app)}/$operation',
      device: device,
      query: {'profileId': profile},
      body: body,
      headers: {
        'Idempotency-Key': sha256.convert(utf8.encode(scope)).toString(),
      },
      expectedStatuses: {204},
    );
  }
}
