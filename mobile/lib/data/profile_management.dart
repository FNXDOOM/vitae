part of 'live_api.dart';

typedef ProfileManagement = ({
  String name,
  String revision,
  int applications,
  int searches,
  String fallbackName,
  bool canDelete,
});

extension LiveProfileManagement on LiveApi {
  Future<ProfileManagement> profileManagement(
    Device device,
    String profile,
  ) async {
    final data = await _request(
      'GET',
      'profiles/manage',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, const {
      'profileId',
      'name',
      'revision',
      'applications',
      'searches',
      'fallbackName',
      'canDelete',
    });
    final revision = _requiredProjectionString(data, 'revision');
    final applications = data['applications'], searches = data['searches'];
    if (data['profileId'] != profile ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        applications is! int ||
        applications < 0 ||
        searches is! int ||
        searches < 0 ||
        data['name'] is! String ||
        data['fallbackName'] is! String) {
      throw const FormatException('Invalid profile details.');
    }
    return (
      name: data['name'] as String,
      revision: revision,
      applications: applications,
      searches: searches,
      fallbackName: data['fallbackName'] as String,
      canDelete: _requiredProjectionBool(data, 'canDelete'),
    );
  }

  Future<String> manageProfile(
    Device device,
    String profile,
    Json body,
    String key,
  ) async {
    final result = await _request(
      'POST',
      'profiles/manage',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      body: body,
      expectedStatuses: {200},
    );
    _expectProjectionFields(result, const {'profileId'});
    final selected = _requiredProjectionString(result, 'profileId');
    if ((body['action'] == 'RENAME') != (selected == profile)) {
      throw const FormatException('Unexpected profile selection.');
    }
    return selected;
  }
}

// Never let a profile choice cross servers or survive a different pairing.
extension ProfileSelection on Device {
  static const _selection = 'dossier.profile.v1';

  Future<String?> selectedProfile() async {
    final raw = await Device._storage.read(key: _selection);
    if (raw == null) return null;
    final data = jsonDecode(raw);
    if (data is Json &&
        data['deviceId'] == deviceId &&
        data['origin'] == origin.origin &&
        data['profile'] is String) {
      return data['profile'] as String;
    }
    return null;
  }

  Future<void> rememberProfile(String profile) => Device._storage.write(
    key: _selection,
    value: jsonEncode({
      'deviceId': deviceId,
      'origin': origin.origin,
      'profile': profile,
    }),
  );
}
