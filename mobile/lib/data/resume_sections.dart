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
  List<ResumeSectionRow> rows,
  bool split,
  bool addresses,
  bool entrySkills,
});

extension LiveResumeSections on LiveApi {
  Future<ResumeSections> resumeSections(Device device, String profile) async {
    final data = await _request(
      'GET',
      'profile/resume-sections',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, const {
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
      rows: rows,
      split: split,
      addresses: _requiredProjectionBool(data, 'addresses'),
      entrySkills: _requiredProjectionBool(data, 'entrySkills'),
    );
  }

  Future<void> saveResumeSection(Device device, String profile, Json body) =>
      _saveResumePreference(device, profile, 'resume-sections', body);
}
