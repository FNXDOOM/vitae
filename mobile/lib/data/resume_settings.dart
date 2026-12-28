part of 'live_api.dart';

typedef ResumeSettings = ({
  String revision,
  Map<String, String> themes,
  List<String> languages,
  Json values,
});

extension LiveResumeSettings on LiveApi {
  Future<ResumeSettings> resumeSettings(Device device, String profile) async {
    final data = await _request(
      'GET',
      'profile/resume-settings',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, const {
      'profileId',
      'revision',
      'themes',
      'languages',
      'themeId',
      'language',
      'fit',
      'projects',
      'items',
    });
    final revision = _requiredProjectionString(data, 'revision');
    final themes = _pdfChoices(data['themes']);
    final languages = List<String>.from(data['languages'] as List);
    bool limit(dynamic v) => v is int && v >= 0 && v <= 20;
    if (data['profileId'] != profile ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        data['themeId'] != 'editorial' &&
            !themes.containsKey(data['themeId']) ||
        languages.isEmpty ||
        languages.any((s) => s.trim().isEmpty) ||
        languages.toSet().length != languages.length ||
        data['language'] is! String ||
        data['fit'] is! bool ||
        !limit(data['projects']) ||
        !limit(data['items'])) {
      throw const FormatException('Invalid résumé settings.');
    }
    return (
      revision: revision,
      themes: themes,
      languages: languages,
      values: {
        for (final key in const [
          'themeId',
          'language',
          'fit',
          'projects',
          'items',
        ])
          key: data[key],
      },
    );
  }

  Future<void> saveResumeSettings(Device device, String profile, Json body) =>
      _saveResumePreference(device, profile, 'resume-settings', body);

  Future<void> _saveResumePreference(
    Device device,
    String profile,
    String operation,
    Json body,
  ) async {
    final scope = jsonEncode([
      '$operation-v1',
      device.origin.origin,
      device.deviceId,
      profile,
      body,
    ]);
    await _request(
      'POST',
      'profile/$operation',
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
