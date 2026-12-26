part of 'live_api.dart';

const profileLevels = {
  'intern': 'Internship',
  'junior': 'Entry level',
  'mid': 'Mid level',
  'senior': 'Senior',
  'lead': 'Lead or director',
};

typedef ProfileTarget = ({
  String revision,
  Json? levels,
  Json workplace,
  bool seen,
});

bool _validWorkplace(Json value) {
  _expectProjectionFields(value, const {
    'modes',
    'radiusKm',
    'otherPlaces',
    'remoteOpenTo',
    'remoteCountries',
    'relocate',
    'relocatePlaces',
  });
  final modes = value['modes'], codes = value['remoteCountries'];
  final country = RegExp(r'^[a-z]{2}$');
  bool places(dynamic values) =>
      values is List &&
      values.length <= 20 &&
      values.every(
        (v) => v is String && v.trim().isNotEmpty && v.length <= 100,
      );
  return modes is List &&
      modes.isNotEmpty &&
      modes.length <= 3 &&
      modes.every(const {'ONSITE', 'HYBRID', 'REMOTE'}.contains) &&
      value['radiusKm'] is int &&
      const {10, 25, 50, 100, 200}.contains(value['radiusKm']) &&
      const {
        'country',
        'countries',
        'anywhere',
      }.contains(value['remoteOpenTo']) &&
      codes is List &&
      codes.length <= 60 &&
      codes.every((v) => v is String && country.hasMatch(v)) &&
      value['relocate'] is bool &&
      places(value['otherPlaces']) &&
      places(value['relocatePlaces']);
}

extension LiveProfileTarget on LiveApi {
  Future<ProfileTarget> profileTarget(Device device, String profile) async {
    final data = await _request(
      'GET',
      'profile/target',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, const {
      'profileId',
      'revision',
      'levels',
      'workplace',
      'seen',
    });
    final revision = _requiredProjectionString(data, 'revision');
    final workplace = data['workplace'], levels = data['levels'];
    if (data['profileId'] != profile ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        workplace is! Json ||
        !_validWorkplace(workplace) ||
        levels != null &&
            (levels is! Json ||
                levels.length != 2 ||
                !profileLevels.containsKey(levels['from']) ||
                !profileLevels.containsKey(levels['to']))) {
      throw const FormatException('Invalid job preferences.');
    }
    return (
      revision: revision,
      levels: levels as Json?,
      workplace: workplace,
      seen: _requiredProjectionBool(data, 'seen'),
    );
  }

  Future<void> changeProfileTarget(
    Device device,
    String profile,
    Json body,
    String key,
  ) async {
    await _request(
      'POST',
      'profile/target',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      body: body,
      expectedStatuses: {204},
    );
  }
}
