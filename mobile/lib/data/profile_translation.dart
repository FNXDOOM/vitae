part of 'live_api.dart';

typedef TranslationOutcome = ({String profileId, String status});

const _translationStatuses = <String>{
  'QUEUED',
  'RUNNING',
  'DONE',
  'FAILED',
  'UNKNOWN',
};

extension LiveProfileTranslation on LiveApi {
  Future<TranslationOutcome> translateProfile(
    Device device,
    String source,
    Json body,
    String key,
  ) async {
    if (body['action'] != 'TRANSLATE') {
      throw const FormatException('Invalid profile translation action.');
    }
    final result = await _request(
      'POST',
      'profiles/manage',
      device: device,
      query: {'profileId': source},
      headers: {'Idempotency-Key': key},
      body: body,
      expectedStatuses: {200, 202},
    );
    return _translationOutcome(result, mustDifferFrom: source);
  }

  Future<TranslationOutcome> profileTranslationStatus(
    Device device,
    String source,
    String copy,
  ) async {
    final result = await _request(
      'GET',
      'profiles/$source/translations/$copy',
      device: device,
      expectedStatuses: {200},
    );
    return _translationOutcome(result, expectedCopy: copy);
  }

  TranslationOutcome _translationOutcome(
    Json result, {
    String? expectedCopy,
    String? mustDifferFrom,
  }) {
    assert(expectedCopy == null || mustDifferFrom == null);
    _expectProjectionFields(result, const {'profileId', 'status'});
    final status = _requiredProjectionString(result, 'status');
    if (!_translationStatuses.contains(status)) {
      throw const FormatException('Unexpected translation status.');
    }
    final profile = _requiredProjectionString(result, 'profileId');
    if (profile.isEmpty ||
        (expectedCopy != null && profile != expectedCopy) ||
        (mustDifferFrom != null && profile == mustDifferFrom)) {
      throw const FormatException('Unexpected translated profile target.');
    }
    return (profileId: profile, status: status);
  }
}
