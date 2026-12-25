part of 'live_api.dart';

typedef ProfileEntries = ({List<Json> items, Map<String, String> skills});

enum EntrySection {
  projects('Projects', 'project', 'name'),
  education('Education', 'education entry', 'degree'),
  certifications('Certifications', 'certification', 'name'),
  publications('Publications', 'publication', 'citation'),
  references('References', 'reference', 'name');

  const EntrySection(this.title, this.label, this.titleField);
  final String title, label, titleField;
  bool get ordered => this == certifications || this == publications;
}

const referenceFieldLimits = {
  'name': 200,
  'relation': 200,
  'company': 200,
  'email': 320,
  'phone': 60,
};

void _validateProfileEntry(Json row, EntrySection section) {
  final limits = switch (section) {
    EntrySection.projects => const {'name': 200, 'link': 500, 'bullets': 10000},
    EntrySection.education => const {
      'degree': 200,
      'school': 200,
      'notes': 5000,
    },
    EntrySection.certifications => const {
      'name': 300,
      'issuer': 200,
      'credentialId': 200,
      'link': 500,
    },
    EntrySection.publications => const {'citation': 3000, 'link': 500},
    EntrySection.references => referenceFieldLimits,
  };
  final project = section == EntrySection.projects;
  final toggle = switch (section) {
    EntrySection.references => null,
    EntrySection.certifications || EntrySection.publications => 'onResumes',
    _ => 'current',
  };
  final dateFields = switch (section) {
    EntrySection.certifications => const [
      'year',
      'month',
      'expiryYear',
      'expiryMonth',
    ],
    EntrySection.publications || EntrySection.references => const <String>[],
    _ => const ['startYear', 'startMonth', 'endYear', 'endMonth'],
  };
  _expectProjectionFields(row, {
    'id',
    'revision',
    ?toggle,
    ...dateFields,
    ...limits.keys,
    if (project) 'skillIds',
  });
  if ((row['id'] as String).isEmpty ||
      !_isRegenerationTimestamp(row['revision'] as String) ||
      (toggle != null && row[toggle] is! bool) ||
      limits.entries.any((e) => (row[e.key] as String).length > e.value)) {
    throw const FormatException('Invalid profile entry.');
  }
  for (final field in dateFields) {
    final year = field.toLowerCase().endsWith('year');
    _experienceDate(row, field, year ? 1900 : 1, year ? 2100 : 12);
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
    required EntrySection section,
  }) async {
    final items = <Json>[];
    final ids = <String>{};
    final skills = <String, String>{};
    String? after;
    do {
      final data = await _request(
        'GET',
        'profile/${section.name}',
        device: device,
        query: {'profileId': profile, 'after': ?after},
        expectedStatuses: {200},
      );
      final choices =
          section == EntrySection.projects &&
          after == null &&
          data.containsKey('skills');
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
        _validateProfileEntry(row, section);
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
    required EntrySection section,
  }) async {
    final creating = body['action'] == 'CREATE';
    if (body['action'] == 'REORDER') {
      if (!section.ordered) {
        throw const FormatException('Unsupported entry order.');
      }
    } else if (!creating) {
      _validateProfileEntry(body['entry'] as Json, section);
    }
    final result = await _request(
      'POST',
      'profile/${section.name}',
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
