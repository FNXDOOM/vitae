part of 'live_api.dart';

typedef ProfileEntries = ({List<Json> items, Map<String, String> skills});

void _validateProfileEntry(Json row, bool project) {
  final limits = project
      ? const {'name': 200, 'link': 500, 'bullets': 10000}
      : const {'degree': 200, 'school': 200, 'notes': 5000};
  _expectProjectionFields(row, {
    'id',
    'revision',
    'current',
    'startYear',
    'startMonth',
    'endYear',
    'endMonth',
    ...limits.keys,
    if (project) 'skillIds',
  });
  if ((row['id'] as String).isEmpty ||
      !_isRegenerationTimestamp(row['revision'] as String) ||
      row['current'] is! bool ||
      limits.entries.any((e) => (row[e.key] as String).length > e.value)) {
    throw const FormatException('Invalid profile entry.');
  }
  for (final prefix in ['start', 'end']) {
    _experienceDate(row, '${prefix}Year', 1900, 2100);
    _experienceDate(row, '${prefix}Month', 1, 12);
  }
  if (project) {
    final links = List<String>.from(row['skillIds'] as List);
    if (links.length > 1000 ||
        links.contains('') ||
        links.toSet().length != links.length) {
      throw const FormatException('Invalid project links.');
    }
  }
}

extension LiveApiProfileEntries on LiveApi {
  Future<ProfileEntries> profileEntries(
    Device device,
    String profile, {
    required bool project,
  }) async {
    final items = <Json>[];
    final ids = <String>{};
    final skills = <String, String>{};
    String? after;
    do {
      final data = await _request(
        'GET',
        project ? 'profile/projects' : 'profile/education',
        device: device,
        query: {'profileId': profile, 'after': ?after},
        expectedStatuses: {200},
      );
      final choices = project && after == null && data.containsKey('skills');
      _expectProjectionFields(data, {
        'items',
        'profileId',
        'nextCursor',
        if (choices) 'skills',
      });
      final rows = (data['items'] as List).cast<Json>();
      if (data['profileId'] != profile || rows.length > 25) {
        throw const FormatException('Invalid profile page.');
      }
      if (choices) {
        final list = (data['skills'] as List).cast<Json>();
        if (list.length > 1000) throw const FormatException('Too many skills.');
        for (final skill in list) {
          final id = skill['id'] as String;
          if (id.isEmpty || skills.containsKey(id)) {
            throw const FormatException('Invalid skill.');
          }
          skills[id] = skill['name'] as String;
        }
      }
      for (final row in rows) {
        _validateProfileEntry(row, project);
        if (!ids.add(row['id'] as String)) {
          throw const FormatException('Duplicate profile entry.');
        }
        items.add(row);
      }
      after = data['nextCursor'] as String?;
      if (after != null && (rows.isEmpty || after != rows.last['id'])) {
        throw const FormatException('Invalid profile cursor.');
      }
    } while (after != null);
    return (items: items, skills: skills);
  }

  Future<String?> changeProfileEntry(
    Device device,
    String profile,
    Json body,
    String key, {
    required bool project,
  }) async {
    final creating = body['action'] == 'CREATE';
    if (!creating) _validateProfileEntry(body['entry'] as Json, project);
    final result = await _request(
      'POST',
      project ? 'profile/projects' : 'profile/education',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      body: body,
      expectedStatuses: {creating ? 200 : 204},
    );
    if (!creating) return null;
    final id = result['id'] as String;
    if (id.isEmpty) throw const FormatException('Missing created entry ID.');
    return id;
  }
}
