part of 'live_api.dart';

typedef ResumeSectionRow = ({
  String key,
  String name,
  String title,
  bool hidden,
  bool sidebar,
});
typedef ResumeSections = ({
  String revision,
  bool? followsBase,
  List<ResumeSectionRow> rows,
  bool split,
  bool addresses,
  bool entrySkills,
});

extension LiveResumeSections on LiveApi {
  Future<
    ({
      String revision,
      Map<String, String> choices,
      Map<String, String> formats,
    })
  >
  draftSectionChoices(
    Device device,
    String profile,
    String app, {
    bool custom = false,
    bool items = false,
  }) async {
    final operation = items
        ? 'draft-custom-items'
        : custom
        ? 'draft-custom-sections'
        : 'draft-section-additions';
    final data = await _request(
      'GET',
      'applications/${Uri.encodeComponent(app)}/$operation',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, {
      'profileId',
      'applicationId',
      'revision',
      'choices',
    });
    final revision = _requiredProjectionString(data, 'revision');
    if (data['profileId'] != profile ||
        data['applicationId'] != app ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        data['choices'] is! List) {
      throw const FormatException('Invalid profile section choices.');
    }
    final choices = <String, String>{};
    final formats = <String, String>{};
    for (final row in data['choices'] as List) {
      if (row is! Json) throw const FormatException('Invalid section.');
      _expectProjectionFields(row, {'key', 'name', if (items) 'format'});
      final key = _requiredProjectionString(row, 'key');
      if (items) {
        final format = _requiredProjectionString(row, 'format');
        if (!key.startsWith('custom:') ||
            !const {'INLINE', 'ENTRIES', 'LINES'}.contains(format)) {
          throw const FormatException('Invalid custom section format.');
        }
        formats[key] = format;
      }
      if (choices.containsKey(key) || key.length > 100) {
        throw const FormatException('Invalid section key.');
      }
      choices[key] = _requiredProjectionString(row, 'name');
    }
    return (revision: revision, choices: choices, formats: formats);
  }

  Future<void> addDraftSection(
    Device device,
    String profile,
    String app,
    Json body,
  ) => _saveDraftPreference(
    device,
    profile,
    app,
    body.containsKey('item')
        ? body.containsKey('section')
              ? 'draft-custom-items'
              : 'draft-custom-sections'
        : 'draft-section-additions',
    body,
  );

  Future<ResumeSections> resumeSections(
    Device device,
    String profile, {
    String? application,
  }) async {
    final data = await _request(
      'GET',
      application == null
          ? 'profile/resume-sections'
          : 'applications/${Uri.encodeComponent(application)}/draft-sections',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, {
      if (application != null) ...{'applicationId', 'followsBase'},
      'profileId',
      'revision',
      'rows',
      'split',
      'addresses',
      'entrySkills',
    });
    final revision = _requiredProjectionString(data, 'revision');
    final split = _requiredProjectionBool(data, 'split');
    if (data['profileId'] != profile ||
        data['applicationId'] != application ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        data['rows'] is! List) {
      throw const FormatException('Invalid section layout.');
    }
    final keys = <String>{};
    final rows = <ResumeSectionRow>[];
    for (final row in data['rows'] as List) {
      if (row is! Json) throw const FormatException('Invalid section.');
      _expectProjectionFields(row, const {
        'key',
        'name',
        'title',
        'hidden',
        'sidebar',
      });
      final key = _requiredProjectionString(row, 'key');
      final title = row['title'];
      final side = _requiredProjectionBool(row, 'sidebar');
      if (!keys.add(key) ||
          key.runes.length > 100 ||
          title is! String ||
          title.runes.length > 100 ||
          side && !split) {
        throw const FormatException('Invalid section heading.');
      }
      rows.add((
        key: key,
        name: _requiredProjectionString(row, 'name'),
        title: title,
        hidden: _requiredProjectionBool(row, 'hidden'),
        sidebar: side,
      ));
    }
    return (
      revision: revision,
      followsBase: application == null
          ? null
          : _requiredProjectionBool(data, 'followsBase'),
      rows: rows,
      split: split,
      addresses: _requiredProjectionBool(data, 'addresses'),
      entrySkills: _requiredProjectionBool(data, 'entrySkills'),
    );
  }

  Future<void> saveResumeSection(
    Device device,
    String profile,
    Json body, {
    String? application,
  }) => application == null
      ? _saveResumePreference(device, profile, 'resume-sections', body)
      : _saveDraftPreference(
          device,
          profile,
          application,
          'draft-sections',
          body,
        );
}
