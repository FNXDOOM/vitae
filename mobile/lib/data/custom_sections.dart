part of 'live_api.dart';

const _customPath = 'profile/custom-sections';
const _formatPath = 'profile/custom-section-format';
typedef FormatPreview = ({int drafts, String draftRevision});

void _checkHeading(Json row, {bool detail = false}) {
  _expectProjectionFields(row, {
    'id',
    'title',
    'format',
    'countsAs',
    if (detail) ...{'revision', 'items'},
  });
  if ((row['id'] as String).isEmpty ||
      (row['title'] as String).length > 100 ||
      !const {'ENTRIES', 'LINES', 'INLINE'}.contains(row['format']) ||
      !const {
        'EXTRA_ACTIVITIES',
        'EDUCATION',
        'WORK_EXPERIENCE',
      }.contains(row['countsAs'])) {
    throw const FormatException('Invalid custom section.');
  }
}

void _checkCustomItem(Json row) {
  const limits = {
    'title': 3000,
    'subtitle': 300,
    'details': 10000,
    'link': 500,
  };
  _expectProjectionFields(row, {
    'id',
    'startYear',
    'startMonth',
    'endYear',
    'endMonth',
    'current',
    'onResumes',
    ...limits.keys,
  });
  if ((row['id'] as String).isEmpty ||
      row['current'] is! bool ||
      row['onResumes'] is! bool ||
      limits.entries.any((e) => (row[e.key] as String).length > e.value)) {
    throw const FormatException('Invalid custom item.');
  }
  for (final prefix in ['start', 'end']) {
    _experienceDate(row, '${prefix}Year', 1900, 2100);
    _experienceDate(row, '${prefix}Month', 1, 12);
  }
}

extension LiveCustomSections on LiveApi {
  Future<FormatPreview> customFormatPreview(
    Device device,
    String profile,
    String id,
    String revision,
  ) async {
    final data = await _request(
      'GET',
      _formatPath,
      device: device,
      query: {'profileId': profile, 'sectionId': id},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, {
      'profileId',
      'sectionId',
      'revision',
      'draftRevision',
      'drafts',
    });
    final count = data['drafts'];
    final digest = data['draftRevision'];
    if (data['profileId'] != profile ||
        data['sectionId'] != id ||
        count is! int ||
        count < 0 ||
        count > 100 ||
        digest is! String ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(digest)) {
      throw const FormatException('Invalid draft preview.');
    }
    if (data['revision'] != revision) {
      throw const LiveError(
        'This section changed. Reopen it before saving.',
        409,
      );
    }
    return (drafts: count, draftRevision: digest);
  }

  Future<void> changeCustomFormat(
    Device device,
    String profile,
    Json request,
    String key,
  ) async {
    final body = Json.of(request)..remove('action');
    final id = body.remove('sectionId') as String;
    await _request(
      'POST',
      _formatPath,
      device: device,
      query: {'profileId': profile, 'sectionId': id},
      headers: {'Idempotency-Key': key},
      body: body,
      expectedStatuses: {204},
    );
  }

  Future<List<Json>> customSections(Device device, String profile) async {
    final data = await _request(
      'GET',
      _customPath,
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, {'profileId', 'sections'});
    if (data['profileId'] != profile) {
      throw const FormatException('Wrong profile.');
    }
    final rows = (data['sections'] as List).cast<Json>();
    final ids = <String>{};
    for (final row in rows) {
      _checkHeading(row);
      if (!ids.add(row['id'] as String)) {
        throw const FormatException('Repeated section.');
      }
    }
    return rows;
  }

  Future<Json> customSection(Device device, String profile, String id) async {
    final data = await _request(
      'GET',
      _customPath,
      device: device,
      query: {'profileId': profile, 'sectionId': id},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, {'profileId', 'section'});
    final section = data['section'] as Json;
    _checkHeading(section, detail: true);
    if (data['profileId'] != profile ||
        section['id'] != id ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(section['revision'] as String)) {
      throw const FormatException('Unexpected section.');
    }
    final rows = (section['items'] as List).cast<Json>();
    if (rows.length > 500) throw const FormatException('Too many items.');
    final ids = <String>{};
    for (final item in rows) {
      _checkCustomItem(item);
      if (!ids.add(item['id'] as String)) {
        throw const FormatException('Repeated item.');
      }
    }
    return section;
  }

  Future<String?> changeCustomSection(
    Device device,
    String profile,
    Json body,
    String key,
  ) async {
    final create =
        body['action'] == 'CREATE' || body['action'] == 'CREATE_ITEM';
    // Reserve room for the slightly longer RESTORE action before deleting.
    if (body['action'] == 'REMOVE' &&
        utf8.encode(jsonEncode({...body, 'action': 'RESTORE'})).length >
            8 * 1024 * 1024) {
      throw const LiveError(
        'This section is too large to undo here. Manage it in the web app.',
        413,
      );
    }
    final result = await _request(
      'POST',
      _customPath,
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      body: body,
      expectedStatuses: {create ? 200 : 204},
    );
    if (!create) return null;
    final id = result['id'] as String;
    if (id.isEmpty) throw const FormatException('Missing created ID.');
    return id;
  }
}
