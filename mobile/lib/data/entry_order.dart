part of 'live_api.dart';

class EntryOrder {
  const EntryOrder(this.revision, this.manual);
  final String revision;
  final bool manual;

  Json change(List<String> ids) => {
    'revision': revision,
    'order': ids.isEmpty ? 'date' : 'manual',
    if (ids.isNotEmpty) 'ids': ids,
  };
}

extension LiveApiEntryOrder on LiveApi {
  // Keep the ID cursors and response shapes used by older apps. Only apply
  // the complete order after matching every independently fetched row.
  Future<EntryOrder?> applyEntryOrder<T>(
    Device device,
    String profile,
    String section,
    List<T> rows, {
    required String Function(T) id,
    required String Function(T) revision,
  }) async {
    if (rows.length > 1000) return null;
    final data = await _request(
      'GET',
      'profile/entry-order',
      device: device,
      query: {'profileId': profile, 'section': section},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, const {
      'profileId',
      'section',
      'revision',
      'order',
      'items',
    });
    final clocks = (data['items'] as List).cast<Json>();
    final token = data['revision'] as String;
    if (data['profileId'] != profile ||
        data['section'] != section ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(token) ||
        !const {'date', 'manual'}.contains(data['order']) ||
        clocks.length != rows.length) {
      throw const FormatException('Invalid section order.');
    }
    final byId = {for (final row in rows) id(row): row};
    final sorted = <T>[];
    for (final clock in clocks) {
      _expectProjectionFields(clock, const {'id', 'revision'});
      final row = byId.remove(clock['id']);
      if (row == null || revision(row) != clock['revision']) {
        throw const LiveError(
          'Entries changed. Reload to see the latest order.',
          409,
        );
      }
      sorted.add(row);
    }
    rows.setAll(0, sorted);
    return EntryOrder(token, data['order'] == 'manual');
  }

  Future<void> changeEntryOrder(
    Device device,
    String profile,
    String section,
    Json body,
    String key,
  ) async {
    await _request(
      'POST',
      'profile/entry-order',
      device: device,
      query: {'profileId': profile, 'section': section},
      headers: {'Idempotency-Key': key},
      body: body,
      expectedStatuses: {204},
    );
  }
}
