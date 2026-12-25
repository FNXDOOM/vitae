part of 'live_api.dart';

typedef ExperiencePage = ({List<ProfileExperience> items, String? next});
typedef ExperienceDetails = ({
  ProfileExperience entry,
  List<String> skillIds,
  Map<String, String> skills,
});

@immutable
class ProfileExperience {
  const ProfileExperience({
    required this.id,
    required this.revision,
    required this.volunteering,
    required this.role,
    required this.company,
    required this.location,
    required this.descriptor,
    required this.bullets,
    required this.startYear,
    required this.startMonth,
    required this.endYear,
    required this.endMonth,
    required this.current,
  });

  factory ProfileExperience.fromJson(Json row) {
    _expectProjectionFields(row, const {
      'id',
      'revision',
      'volunteering',
      'role',
      'company',
      'location',
      'descriptor',
      'bullets',
      'startYear',
      'startMonth',
      'endYear',
      'endMonth',
      'current',
    });

    final item = ProfileExperience(
      id: row['id'] as String,
      revision: row['revision'] as String,
      volunteering: row['volunteering'] as bool,
      role: row['role'] as String,
      company: row['company'] as String,
      location: row['location'] as String,
      descriptor: row['descriptor'] as String,
      bullets: row['bullets'] as String,
      startYear: _experienceDate(row, 'startYear', 1900, 2100),
      startMonth: _experienceDate(row, 'startMonth', 1, 12),
      endYear: _experienceDate(row, 'endYear', 1900, 2100),
      endMonth: _experienceDate(row, 'endMonth', 1, 12),
      current: row['current'] as bool,
    );
    _validateExperience(item);
    return item;
  }

  final String id;
  final String revision;
  final bool volunteering;
  final String role;
  final String company;
  final String location;
  final String descriptor;
  final String bullets;
  final int? startYear;
  final int? startMonth;
  final int? endYear;
  final int? endMonth;
  final bool current;

  /// The write contract deliberately omits the server-owned volunteering flag.
  Json toSaveJson() {
    _validateExperience(this);
    return {
      'id': id,
      'revision': revision,
      'role': role,
      'company': company,
      'location': location,
      'descriptor': descriptor,
      'bullets': bullets,
      'startYear': startYear,
      'startMonth': startMonth,
      'endYear': endYear,
      'endMonth': endMonth,
      'current': current,
    };
  }
}

int? _experienceDate(Json row, String field, int minimum, int maximum) {
  final value = row[field];
  if (value == null) return null;
  if (value is! int || value < minimum || value > maximum) {
    throw FormatException('Invalid experience date: $field');
  }
  return value;
}

void _validateExperience(ProfileExperience item) {
  if (item.id.isEmpty ||
      !_isRegenerationTimestamp(item.revision) ||
      item.role.length > 200 ||
      item.company.length > 200 ||
      item.location.length > 200 ||
      item.descriptor.length > 300 ||
      item.bullets.length > 10000 ||
      item.startYear != null &&
          (item.startYear! < 1900 || item.startYear! > 2100) ||
      item.endYear != null && (item.endYear! < 1900 || item.endYear! > 2100) ||
      item.startMonth != null &&
          (item.startMonth! < 1 || item.startMonth! > 12) ||
      item.endMonth != null && (item.endMonth! < 1 || item.endMonth! > 12)) {
    throw const FormatException('Invalid profile experience.');
  }
}

extension LiveApiExperience on LiveApi {
  Future<ExperienceDetails> experienceDetails(
    Device device,
    String profile,
    ProfileExperience entry,
  ) async {
    final data = await _request(
      'GET',
      'profile/experience/manage',
      device: device,
      query: {'profileId': profile, 'id': entry.id},
      expectedStatuses: {200},
    );
    final saved = ProfileExperience.fromJson(data['entry'] as Json);
    if (data['profileId'] != profile ||
        saved.volunteering != entry.volunteering ||
        !mapEquals(saved.toSaveJson(), entry.toSaveJson())) {
      throw const LiveError('This role has changed. Reload your profile.', 409);
    }
    final ids = List<String>.from(data['skillIds'] as List);
    final skills = <String, String>{};
    final choices = data['skills'] as List;
    if (ids.length > 1000 ||
        ids.toSet().length != ids.length ||
        choices.length > 1000) {
      throw const FormatException('Invalid skill list.');
    }
    for (final skill in choices.cast<Json>()) {
      final id = skill['id'] as String;
      if (id.isEmpty || skills.containsKey(id)) {
        throw const FormatException('Invalid skill.');
      }
      skills[id] = skill['name'] as String;
    }
    return (entry: saved, skillIds: ids, skills: skills);
  }

  Future<String?> manageExperience(
    Device device,
    String profile,
    Json command,
    String key,
  ) async {
    final creating = command['action'] == 'CREATE';
    final result = await _request(
      'POST',
      'profile/experience/manage',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      body: command,
      expectedStatuses: {creating ? 200 : 204},
    );
    if (!creating) return null;
    final id = result['id'] as String;
    if (id.isEmpty) throw const FormatException('Missing created role ID.');
    return id;
  }

  Future<ExperiencePage> experiences(
    Device device,
    String profile, {
    String? after,
  }) async {
    final data = await _request(
      'GET',
      'profile/experience',
      device: device,
      query: {'profileId': profile, 'after': ?after},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, const {'profileId', 'items', 'nextCursor'});
    if (data['profileId'] != profile) {
      throw const FormatException('Experience profile scope changed.');
    }

    final items = _decodeRequiredList<ProfileExperience>(
      data['items'],
      (value) => ProfileExperience.fromJson(value as Json),
    );
    final next = data['nextCursor'] as String?;
    final ids = <String>{};
    if (items.length > 25 ||
        items.any((item) => !ids.add(item.id)) ||
        next != null &&
            (items.isEmpty || next != items.last.id || next == after)) {
      throw const FormatException('Invalid experience page.');
    }
    return (items: items, next: next);
  }

  Future<void> saveExperience(
    Device device,
    String profile,
    ProfileExperience item,
    String key,
  ) async {
    await _request(
      'POST',
      'profile/experience',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: item.toSaveJson(),
    );
  }
}
