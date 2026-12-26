part of 'live_api.dart';

typedef AskedSkill = ({
  String key,
  String name,
  int count,
  bool covered,
  List<String> companies,
});
typedef AskedRole = ({String id, String label, String promptKey});
typedef AskedSkills = ({
  String revision,
  int postings,
  List<AskedSkill> items,
  List<AskedRole> roles,
});

extension LiveAskedSkills on LiveApi {
  Future<AskedSkills> askedSkills(Device device, String profile) async {
    final data = await _request(
      'GET',
      'profile/asked-skills',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, const {
      'profileId',
      'revision',
      'postings',
      'items',
      'roles',
    });
    final revision = _requiredProjectionString(data, 'revision');
    final postings = data['postings'];
    final items = data['items'], roles = data['roles'];
    if (data['profileId'] != profile ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        postings is! int ||
        postings < 0 ||
        items is! List ||
        items.length > 11 ||
        postings < 5 && items.isNotEmpty ||
        roles is! List ||
        roles.length > 1000) {
      throw const FormatException('Invalid employer demand.');
    }
    final skills = <AskedSkill>[];
    final keys = <String>{}, prompts = <String>{}, ids = <String>{};
    for (final row in items.cast<Json>()) {
      _expectProjectionFields(row, const {
        'key',
        'name',
        'count',
        'covered',
        'companies',
      });
      final key = _requiredProjectionString(row, 'key');
      final count = row['count'], companies = row['companies'];
      if (!keys.add(key) ||
          count is! int ||
          count < 1 ||
          count > postings ||
          companies is! List ||
          companies.length > 3 ||
          companies.any((c) => c is! String || c.isEmpty)) {
        throw const FormatException('Invalid requested skill.');
      }
      final covered = _requiredProjectionBool(row, 'covered');
      if (!covered && prompts.length < 3) prompts.add(key);
      skills.add((
        key: key,
        name: _requiredProjectionString(row, 'name'),
        count: count,
        covered: covered,
        companies: List<String>.from(companies),
      ));
    }
    final choices = <AskedRole>[];
    for (final row in roles.cast<Json>()) {
      _expectProjectionFields(row, const {'id', 'label', 'promptKey'});
      final id = _requiredProjectionString(row, 'id');
      final prompt = row['promptKey'];
      if (!ids.add(id) ||
          prompt is! String ||
          prompt.isNotEmpty && !prompts.contains(prompt)) {
        throw const FormatException('Invalid role prompt.');
      }
      choices.add((
        id: id,
        label: _requiredProjectionString(row, 'label'),
        promptKey: prompt,
      ));
    }
    return (
      revision: revision,
      postings: postings,
      items: skills,
      roles: choices,
    );
  }

  Future<void> changeAskedSkill(
    Device device,
    String profile,
    Json body,
    String key,
  ) async {
    await _request(
      'POST',
      'profile/asked-skills',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      body: body,
      expectedStatuses: {204},
    );
  }
}
