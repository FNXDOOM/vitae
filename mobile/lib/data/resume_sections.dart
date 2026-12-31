part of 'live_api.dart';

typedef DraftEntryAccess = ({
  bool add,
  bool pull,
  bool push,
  bool header,
  bool edit,
  bool skills,
  bool combined,
  bool sync,
});
const noDraftEntries = (
  add: false,
  pull: false,
  push: false,
  header: false,
  edit: false,
  skills: false,
  combined: false,
  sync: false,
);
typedef HeaderPreview = ({String revision, Json header, Json? shared});

enum DraftEntryAction {
  add('draft-entries', 'Add a résumé entry'),
  edit('draft-entry-details', 'Edit entry details'),
  skills('draft-entry-skills', 'Choose entry skills'),
  sync('draft-profile-sync', 'Sync résumé from profile'),
  pull('draft-profile-pull', 'Update from profile'),
  push('draft-profile-push', 'Copy to shared profile');

  const DraftEntryAction(this.path, this.label);
  final String path, label;
  String get sentPath => switch (this) {
    edit => 'sent-entry-details',
    add => 'sent-entries',
    pull => 'sent-profile-pull',
    sync => 'sent-profile-sync',
    push => 'sent-profile-push',
    skills => 'sent-entry-skills',
  };
  bool enabled(DraftEntryAccess a) => switch (this) {
    add => a.add,
    edit => a.edit,
    skills => a.skills,
    sync => a.sync,
    pull => a.pull,
    push => a.push,
  };
}

typedef DraftEntryChoice = ({
  String key,
  String name,
  String mode,
  String detail,
  Json? fields,
});

Json _skillChoices(String id, Json fields) {
  _expectProjectionFields(fields, {'options', 'selected'});
  final options = fields['options'], selected = fields['selected'];
  if (!RegExp(r'^(experience|project):.+$').hasMatch(id) ||
      options is! List ||
      options.isEmpty ||
      options.length > 200 ||
      selected is! List) {
    throw const FormatException();
  }
  final ids = <String>{};
  for (final item in options) {
    if (item is! Json) {
      throw const FormatException();
    }
    _expectProjectionFields(item, {'key', 'name'});
    final key = _requiredProjectionString(item, 'key');
    _requiredProjectionString(item, 'name');
    if (key.length > 200 || !ids.add(key)) {
      throw const FormatException();
    }
  }
  if (selected.any((v) => !ids.remove(v))) {
    throw const FormatException();
  }
  return fields;
}

Json _entryDetails(String id, String section, Json fields) {
  final (prefix, names) = switch (section) {
    'experience' ||
    'volunteering' => ('experience', {'role', 'company', 'descriptor'}),
    'projects' => ('project', {'name', 'link'}),
    'education' => ('education', {'degree', 'school'}),
    'certifications' => ('certification', {'issuer', 'credentialId', 'link'}),
    'publications' => ('publication', {'link'}),
    'custom-entry' => ('custom-entry', {'title', 'subtitle', 'link'}),
    'custom-line' => ('custom-line', {'link'}),
    _ => throw const FormatException(),
  };
  final span = !const {
    'certifications',
    'publications',
    'custom-line',
  }.contains(section);
  final dates = span
      ? {'startYear', 'startMonth', 'endYear', 'endMonth'}
      : section == 'certifications'
      ? {'year', 'month', 'expiryYear', 'expiryMonth'}
      : <String>{};
  _expectProjectionFields(fields, {...names, ...dates, if (span) 'current'});
  if (!id.startsWith('$prefix:') ||
      id.length <= prefix.length + 1 ||
      names.any((n) => fields[n] is! String) ||
      span && fields['current'] is! bool ||
      dates.any((n) => fields[n] != null && fields[n] is! int)) {
    throw const FormatException('Invalid entry details.');
  }
  return fields;
}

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
  Future<HeaderPreview> draftHeader(
    Device device,
    String profile,
    String app, {
    bool sent = false,
  }) async {
    final data = await _request(
      'GET',
      'applications/${Uri.encodeComponent(app)}/${sent ? 'sent-header' : 'draft-header'}',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    final shared = data.containsKey('profileHeader');
    if (sent && shared) throw const FormatException();
    _expectProjectionFields(data, {
      'profileId',
      'applicationId',
      'revision',
      'choices',
      'header',
      if (shared) 'profileHeader',
    });
    final revision = _requiredProjectionString(data, 'revision');
    if (data['profileId'] != profile ||
        data['applicationId'] != app ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        data['choices'] is! List ||
        (data['choices'] as List).isNotEmpty) {
      throw const FormatException();
    }
    Json parse(String key) {
      final value = data[key] as Json;
      _expectProjectionFields(value, {
        'name',
        'headline',
        'email',
        'phone',
        'city',
        'country',
        'links',
      });
      final links = value['links'] as List;
      if (links.length > 8 ||
          value.entries.any((e) => e.key != 'links' && e.value is! String)) {
        throw const FormatException();
      }
      for (final link in links.cast<Json>()) {
        _expectProjectionFields(link, {'label', 'url'});
        if (link.values.any((v) => v is! String)) {
          throw const FormatException();
        }
      }
      return value;
    }

    return (
      revision: revision,
      header: parse('header'),
      shared: shared ? parse('profileHeader') : null,
    );
  }

  Future<void> saveDraftHeader(
    Device device,
    String profile,
    String app,
    Json body, {
    bool sent = false,
  }) => _saveDraftPreference(
    device,
    profile,
    app,
    sent ? 'sent-header' : 'draft-header',
    body,
  );

  Future<({String revision, List<DraftEntryChoice> choices})> draftEntryChoices(
    Device device,
    String profile,
    String app,
    DraftEntryAction action, {
    bool sent = false,
  }) async {
    final data = await _request(
      'GET',
      'applications/${Uri.encodeComponent(app)}/${sent ? action.sentPath : action.path}',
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
      throw const FormatException('Invalid draft preview.');
    }
    final seen = <String>{};
    final choices = <DraftEntryChoice>[];
    for (final row in data['choices'] as List) {
      if (row is! Json) {
        throw const FormatException();
      }
      final manual = action == DraftEntryAction.add;
      final editing = action == DraftEntryAction.edit;
      final skills = action == DraftEntryAction.skills;
      _expectProjectionFields(row, {
        'key',
        'name',
        if (!manual) 'format',
        if (editing || skills) 'fields',
        if (!manual && !editing && !skills && row.containsKey('detail'))
          'detail',
      });
      final key = _requiredProjectionString(row, 'key');
      final mode = manual ? 'NEW' : _requiredProjectionString(row, 'format');
      if (!seen.add(key) ||
          key.length > (action == DraftEntryAction.sync ? 207 : 200) ||
          switch (action) {
            DraftEntryAction.skills =>
              mode != 'SKILLS' || row['fields'] is! Json,
            DraftEntryAction.sync => switch (mode) {
              'TAKE' => key.length > 200 || row['detail'] is! String,
              'UPDATE' =>
                key != 'refresh' &&
                    (!key.startsWith('update:') || row['detail'] is! String),
              'ADD' => !key.startsWith('add:'),
              _ => true,
            },
            DraftEntryAction.edit => row['fields'] is! Json,
            DraftEntryAction.add => !const {
              'experience',
              'volunteering',
              'projects',
              'education',
              'certifications',
              'publications',
            }.contains(key),
            DraftEntryAction.pull => mode != 'ADD' && mode != 'UPDATE',
            DraftEntryAction.push =>
              mode != 'SHARE' || row['detail'] is! String,
          }) {
        throw const FormatException('Invalid draft entry.');
      }
      choices.add((
        key: key,
        name: _requiredProjectionString(row, 'name'),
        mode: mode,
        detail: row['detail'] as String? ?? '',
        fields: skills
            ? _skillChoices(key, row['fields'] as Json)
            : editing
            ? _entryDetails(key, mode, row['fields'] as Json)
            : null,
      ));
    }
    return (revision: revision, choices: choices);
  }

  Future<void> saveDraftEntry(
    Device device,
    String profile,
    String app,
    DraftEntryAction action,
    Json body, {
    bool sent = false,
  }) {
    return _saveDraftPreference(
      device,
      profile,
      app,
      sent ? action.sentPath : action.path,
      body,
    );
  }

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
    bool sent = false,
  }) async {
    final operation = _sectionOperation(
      sent: sent,
      custom: custom,
      items: items,
    );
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

  String _sectionOperation({
    required bool sent,
    required bool custom,
    required bool items,
  }) {
    if (items && custom) throw const FormatException();
    if (items) return sent ? 'sent-custom-items' : 'draft-custom-items';
    if (custom) return sent ? 'sent-custom-sections' : 'draft-custom-sections';
    if (sent) throw const FormatException();
    return 'draft-section-additions';
  }

  Future<void> addDraftSection(
    Device device,
    String profile,
    String app,
    Json body, {
    bool sent = false,
  }) => _saveDraftPreference(
    device,
    profile,
    app,
    _sectionOperation(
      sent: sent,
      custom: body.containsKey('item') && !body.containsKey('section'),
      items: body.containsKey('item') && body.containsKey('section'),
    ),
    body,
  );

  Future<ResumeSections> resumeSections(
    Device device,
    String profile, {
    String? application,
    bool sentLayout = false,
  }) async {
    if (sentLayout && application == null) throw const FormatException();
    final data = await _request(
      'GET',
      application == null
          ? 'profile/resume-sections'
          : 'applications/${Uri.encodeComponent(application)}/${sentLayout ? 'sent' : 'draft'}-sections',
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
        sentLayout && data['followsBase'] != false ||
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
    bool sentLayout = false,
  }) {
    if (sentLayout &&
        (application == null ||
            body['confirm'] != true ||
            body['action'] == 'FOLLOW')) {
      throw const FormatException();
    }
    return application == null
        ? _saveResumePreference(device, profile, 'resume-sections', body)
        : _saveDraftPreference(
            device,
            profile,
            application,
            sentLayout ? 'sent-sections' : 'draft-sections',
            body,
          );
  }
}
