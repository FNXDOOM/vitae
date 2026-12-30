import 'dart:async';
import 'dart:convert';

import 'package:crypto/crypto.dart' show sha256;
import 'package:flutter/foundation.dart' show immutable;
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import 'document_lock.dart'
    if (dart.library.js_interop) 'document_lock_web.dart';
import 'live_api.dart';

enum RegenerationAttemptPhase {
  starting('starting'),
  pending('pending'),
  ambiguous('ambiguous'),
  failed('failed');

  const RegenerationAttemptPhase(this.wireName);

  final String wireName;

  static RegenerationAttemptPhase fromWireName(String value) {
    for (final phase in values) {
      if (phase.wireName == value) return phase;
    }
    throw const FormatException('Unknown regeneration attempt phase.');
  }
}

@immutable
class RegenerationAttemptScope {
  const RegenerationAttemptScope({
    required this.deviceId,
    required this.origin,
    required this.profileId,
    required this.applicationId,
    required this.kind,
    required this.unitId,
  });

  factory RegenerationAttemptScope.fromDevice(
    Device device,
    String profileId,
    String applicationId,
    RegenerationKind kind,
    String unitId,
  ) => RegenerationAttemptScope(
    deviceId: device.deviceId,
    origin: device.origin.origin,
    profileId: profileId,
    applicationId: applicationId,
    kind: kind,
    unitId: unitId,
  );

  final String deviceId;
  final String origin;
  final String profileId;
  final String applicationId;
  final RegenerationKind kind;
  final String unitId;

  bool matchesDevice(Device device, String profileId, String applicationId) =>
      deviceId == device.deviceId &&
      origin == device.origin.origin &&
      this.profileId == profileId &&
      this.applicationId == applicationId;

  bool sameScope(RegenerationAttemptScope other) =>
      deviceId == other.deviceId &&
      origin == other.origin &&
      profileId == other.profileId &&
      applicationId == other.applicationId &&
      kind == other.kind &&
      unitId == other.unitId;
}

@immutable
class RegenerationAttemptRecord {
  const RegenerationAttemptRecord({
    required this.scope,
    required this.expectedDocumentRevision,
    required this.idempotencyKey,
    required this.jobId,
    required this.phase,
  });

  factory RegenerationAttemptRecord.fromJson(Json data) {
    _expectFields(data, const {
      'deviceId',
      'origin',
      'profileId',
      'applicationId',
      'kind',
      'unitId',
      'expectedDocumentRevision',
      'idempotencyKey',
      'jobId',
      'phase',
    });
    if (!data.containsKey('jobId')) {
      throw const FormatException('Missing regeneration jobId.');
    }
    final jobValue = data['jobId'];
    if (jobValue != null && jobValue is! String) {
      throw const FormatException('Invalid regeneration job identifier.');
    }
    final record = RegenerationAttemptRecord(
      scope: RegenerationAttemptScope(
        deviceId: _requiredString(data, 'deviceId'),
        origin: _requiredString(data, 'origin'),
        profileId: _requiredString(data, 'profileId'),
        applicationId: _requiredString(data, 'applicationId'),
        kind: RegenerationKind.fromWireName(_requiredString(data, 'kind')),
        unitId: _requiredString(data, 'unitId'),
      ),
      expectedDocumentRevision: _requiredString(
        data,
        'expectedDocumentRevision',
      ),
      idempotencyKey: _requiredString(data, 'idempotencyKey'),
      jobId: jobValue as String?,
      phase: RegenerationAttemptPhase.fromWireName(
        _requiredString(data, 'phase'),
      ),
    );
    try {
      record.validate();
    } on StateError {
      throw const FormatException('Invalid regeneration attempt record.');
    }
    return record;
  }

  final RegenerationAttemptScope scope;
  final String expectedDocumentRevision;
  final String idempotencyKey;
  final String? jobId;
  final RegenerationAttemptPhase phase;

  void validate() {
    if (scope.deviceId.isEmpty ||
        scope.deviceId.length > 128 ||
        scope.deviceId.codeUnits.any((unit) => unit < 0x21 || unit > 0x7e)) {
      throw StateError('Invalid regeneration device identifier.');
    }
    try {
      if (serverOrigin(scope.origin).origin != scope.origin) {
        throw StateError('Invalid regeneration origin.');
      }
    } on Object {
      throw StateError('Invalid regeneration origin.');
    }
    if (scope.profileId.isEmpty || scope.applicationId.isEmpty) {
      throw StateError('Invalid regeneration scope.');
    }
    if (scope.kind == RegenerationKind.requirements
        ? scope.unitId != 'checkRequirements'
        : scope.kind == RegenerationKind.message
        ? scope.unitId != 'writeMessage'
        : scope.kind == RegenerationKind.interview
        ? scope.unitId != 'prepareInterview'
        : scope.kind == RegenerationKind.question
        ? scope.unitId != 'ask'
        : scope.kind == RegenerationKind.documentSet
        ? scope.unitId != 'refineSet'
        : scope.kind == RegenerationKind.email
        ? scope.unitId != 'refine' && scope.unitId != 'writeEmail'
        : !scope.kind.allowsUnit(scope.unitId)) {
      throw StateError('Invalid regeneration unit identifier.');
    }
    if (!_isTimestamp(expectedDocumentRevision)) {
      throw StateError('Invalid regeneration document revision.');
    }
    if (idempotencyKey.length < 16 ||
        idempotencyKey.length > 128 ||
        idempotencyKey.codeUnits.any((unit) => unit < 0x21 || unit > 0x7e)) {
      throw StateError('Invalid regeneration idempotency key.');
    }
    if (jobId != null &&
        (jobId!.isEmpty || jobId!.length > 100 || jobId!.contains('/'))) {
      throw StateError('Invalid regeneration job identifier.');
    }
    if (phase == RegenerationAttemptPhase.starting && jobId != null ||
        (phase == RegenerationAttemptPhase.pending ||
                phase == RegenerationAttemptPhase.failed) &&
            jobId == null) {
      throw StateError('Regeneration phase and jobId disagree.');
    }
  }

  bool sameAttempt(RegenerationAttemptRecord other) =>
      scope.sameScope(other.scope) && idempotencyKey == other.idempotencyKey;

  Json toJson() {
    validate();
    return {
      'deviceId': scope.deviceId,
      'origin': scope.origin,
      'profileId': scope.profileId,
      'applicationId': scope.applicationId,
      'kind': scope.kind.wireName,
      'unitId': scope.unitId,
      'expectedDocumentRevision': expectedDocumentRevision,
      'idempotencyKey': idempotencyKey,
      'jobId': jobId,
      'phase': phase.wireName,
    };
  }
}

class RegenerationAttemptStoreQueue {
  RegenerationAttemptStoreQueue();

  static final shared = RegenerationAttemptStoreQueue();
  Future<void>? _tail;

  Future<T> run<T>(Future<T> Function() action) async {
    final previous = _tail ?? Future.value();
    final done = Completer<void>();
    _tail = done.future;
    await previous;
    try {
      return await action();
    } finally {
      // Release the completed Future and its zone only if nobody queued behind us.
      if (identical(_tail, done.future)) _tail = null;
      done.complete();
    }
  }
}

class RegenerationAttemptStore {
  RegenerationAttemptStore({
    FlutterSecureStorage? storage,
    RegenerationAttemptStoreQueue? queue,
    this.wholeDocument = false,
    this.webScope,
  }) : _storage = storage ?? FlutterSecureStorage(),
       _queue = queue ?? RegenerationAttemptStoreQueue.shared;

  static const storageKey = 'dossier.regeneration.attempts.v1';
  final bool wholeDocument;
  final String? webScope;
  String get _key => !wholeDocument
      ? storageKey
      : webScope == null
      ? 'dossier.document.ai.v1'
      : 'dossier.document.ai.web.v1.$webScope';
  RegenerationAttemptStore forDocuments({
    Device? device,
    String? profile,
    String? application,
  }) => RegenerationAttemptStore(
    storage: _storage,
    queue: _queue,
    wholeDocument: true,
    webScope: device != null && device.browser
        ? sha256
              .convert(
                utf8.encode(
                  jsonEncode([
                    device.origin.origin,
                    device.deviceId,
                    profile,
                    application,
                  ]),
                ),
              )
              .toString()
        : null,
  );

  final FlutterSecureStorage _storage;
  final RegenerationAttemptStoreQueue _queue;

  Future<T> _serialized<T>(Future<T> Function() action) =>
      _queue.run(() => webScope == null ? action() : withDocumentLock(action));

  Future<List<RegenerationAttemptRecord>> readAll() =>
      _queue.run(() async => List.unmodifiable(await _readAllUnlocked()));

  // Only for a definitive refusal of the initial document POST. A failed
  // lookup or a lost response cannot establish that the job never started.
  Future<void> rejectDocumentStart(
    RegenerationAttemptRecord saved,
    LiveError refusal,
  ) => _serialized(() async {
    saved.validate();
    if (!wholeDocument ||
        saved.phase != RegenerationAttemptPhase.starting ||
        !const {
          400,
          401,
          403,
          404,
          409,
          413,
          415,
          422,
        }.contains(refusal.status)) {
      throw StateError('Document outcome is not a confirmed refusal.');
    }
    final records = await _readAllUnlocked();
    final index = _scopeIndex(records, saved.scope);
    if (index < 0 ||
        !records[index].sameAttempt(saved) ||
        records[index].phase != saved.phase ||
        records[index].expectedDocumentRevision !=
            saved.expectedDocumentRevision) {
      throw StateError('Document request changed.');
    }
    records.removeAt(index);
    await _writeAllUnlocked(records);
  });

  Future<void> checkDocumentStart(
    RegenerationAttemptRecord saved, {
    required bool Function() isCurrent,
  }) => _serialized(() async {
    saved.validate();
    final records = await _readAllUnlocked();
    if (!wholeDocument ||
        !isCurrent() ||
        saved.phase != RegenerationAttemptPhase.starting ||
        !records.any(
          (r) =>
              r.sameAttempt(saved) &&
              r.phase == saved.phase &&
              r.expectedDocumentRevision == saved.expectedDocumentRevision,
        )) {
      throw StateError('Saved document request changed.');
    }
  });

  // Re-read inside the same queue as live attempts. A response from an old
  // viewer must never clear a replacement or reverse a final quarantine.
  Future<void> reconcilePending(
    RegenerationAttemptRecord saved, {
    required bool Function() isCurrent,
    RegenerationProjection? projection,
    bool ambiguous = false,
  }) => _serialized(() async {
    saved.validate();
    final records = await _readAllUnlocked();
    if (!isCurrent()) throw StateError('Viewer closed.');
    final index = _scopeIndex(records, saved.scope);
    if (index < 0) throw StateError('Saved attempt missing.');
    final current = records[index];
    if (saved.phase != RegenerationAttemptPhase.pending ||
        !RegExp(r'^[A-Za-z0-9_-]{1,100}$').hasMatch(saved.jobId!) ||
        current.phase != RegenerationAttemptPhase.pending ||
        !current.sameAttempt(saved) ||
        current.expectedDocumentRevision != saved.expectedDocumentRevision ||
        current.jobId != saved.jobId ||
        (projection != null && projection.jobId != current.jobId)) {
      throw StateError('Saved attempt changed.');
    }
    final unknown =
        ambiguous ||
        projection?.outcomeUnknown == true ||
        projection?.retryable == true ||
        (projection?.error != null &&
            projection?.status != RegenerationJobStatus.failed);
    if (unknown || projection?.status == RegenerationJobStatus.failed) {
      records[index] = RegenerationAttemptRecord(
        scope: current.scope,
        expectedDocumentRevision: current.expectedDocumentRevision,
        idempotencyKey: current.idempotencyKey,
        jobId: current.jobId,
        phase: unknown
            ? RegenerationAttemptPhase.ambiguous
            : RegenerationAttemptPhase.failed,
      );
    } else if (projection?.isConfirmedSuccess == true) {
      records.removeAt(index);
    } else {
      return; // Preflight or a nonterminal status.
    }
    await _writeAllUnlocked(records);
  });

  Future<RegenerationAttemptRecord> create(RegenerationAttemptRecord record) =>
      _serialized(() async {
        record.validate();
        if (!wholeDocument &&
            !record.scope.kind.allowsUnit(record.scope.unitId)) {
          throw StateError('Wrong attempt type.');
        }
        final records = await _readAllUnlocked();
        for (final existing in records) {
          if (wholeDocument &&
              existing.scope.deviceId == record.scope.deviceId &&
              existing.scope.origin == record.scope.origin &&
              existing.scope.profileId == record.scope.profileId &&
              existing.scope.applicationId == record.scope.applicationId) {
            return existing;
          }
          if (existing.scope.sameScope(record.scope)) return existing;
        }
        await _writeAllUnlocked([...records, record]);
        return record;
      });

  Future<void> update(RegenerationAttemptRecord record) =>
      _serialized(() async {
        record.validate();
        final records = await _readAllUnlocked();
        final index = _scopeIndex(records, record.scope);
        if (index < 0) {
          throw StateError('No saved regeneration attempt exists.');
        }
        final existing = records[index];
        if (existing.idempotencyKey != record.idempotencyKey ||
            existing.expectedDocumentRevision !=
                record.expectedDocumentRevision) {
          throw StateError('Regeneration attempt key changed.');
        }
        if (existing.jobId != null && existing.jobId != record.jobId) {
          throw StateError('Regeneration job identity changed.');
        }
        if (existing.jobId == null &&
            record.jobId != null &&
            existing.phase != RegenerationAttemptPhase.starting) {
          throw StateError('A quarantined attempt cannot acquire a job.');
        }
        if ((existing.phase == RegenerationAttemptPhase.ambiguous ||
                existing.phase == RegenerationAttemptPhase.failed) &&
            existing.phase != record.phase) {
          throw StateError('Regeneration quarantine is final.');
        }
        if (existing.phase == RegenerationAttemptPhase.pending &&
            record.phase == RegenerationAttemptPhase.starting) {
          throw StateError('Regeneration attempt moved backwards.');
        }
        records[index] = record;
        await _writeAllUnlocked(records);
      });

  Future<void> clear(
    RegenerationAttemptRecord record,
    AttemptResult projection,
  ) => _serialized(() async {
    if (wholeDocument != (projection is DocumentAIResult)) {
      throw StateError('Wrong attempt type.');
    }
    record.validate();
    if (!projection.isConfirmedSuccess ||
        record.jobId == null ||
        projection.jobId != record.jobId) {
      throw StateError('Regeneration outcome is not confirmed.');
    }
    final records = await _readAllUnlocked();
    final index = _scopeIndex(records, record.scope);
    if (index < 0) return;
    final existing = records[index];
    if (existing.idempotencyKey != record.idempotencyKey ||
        existing.expectedDocumentRevision != record.expectedDocumentRevision) {
      throw StateError('Regeneration attempt key changed.');
    }
    if (existing.phase != RegenerationAttemptPhase.starting &&
        existing.phase != RegenerationAttemptPhase.pending) {
      throw StateError('Regeneration quarantine is final.');
    }
    if (existing.jobId != null && existing.jobId != projection.jobId) {
      throw StateError('Regeneration job identity changed.');
    }
    records.removeAt(index);
    await _writeAllUnlocked(records);
  });

  static int _scopeIndex(
    List<RegenerationAttemptRecord> records,
    RegenerationAttemptScope scope,
  ) {
    for (var index = 0; index < records.length; index += 1) {
      if (records[index].scope.sameScope(scope)) return index;
    }
    return -1;
  }

  Future<List<RegenerationAttemptRecord>> _readAllUnlocked() async {
    final raw = await _storage.read(key: _key);
    if (raw == null) {
      if (webScope != null && await _storage.containsKey(key: _key)) {
        throw const FormatException('Unreadable browser request.');
      }
      return const <RegenerationAttemptRecord>[];
    }
    final dynamic decoded;
    try {
      decoded = jsonDecode(raw);
    } on FormatException {
      throw const FormatException('Malformed regeneration attempt storage.');
    }
    if (decoded is! Json) {
      throw const FormatException('Malformed regeneration attempt storage.');
    }
    _expectFields(decoded, const {'version', 'attempts'});
    if (decoded['version'] != 1 || decoded['attempts'] is! List<dynamic>) {
      throw const FormatException('Unsupported regeneration attempt storage.');
    }
    final records = <RegenerationAttemptRecord>[];
    for (final value in decoded['attempts'] as List<dynamic>) {
      if (value is! Json) {
        throw const FormatException('Malformed regeneration attempt record.');
      }
      final record = RegenerationAttemptRecord.fromJson(value);
      if (!wholeDocument &&
          !record.scope.kind.allowsUnit(record.scope.unitId)) {
        throw const FormatException('Wrong attempt type.');
      }
      if (records.any((existing) => existing.scope.sameScope(record.scope))) {
        throw const FormatException('Duplicate regeneration attempt scope.');
      }
      records.add(record);
    }
    return records;
  }

  Future<void> _writeAllUnlocked(List<RegenerationAttemptRecord> records) {
    if (webScope != null && records.isEmpty) return _storage.delete(key: _key);
    return _storage.write(
      key: _key,
      value: jsonEncode({
        'version': 1,
        'attempts': records.map((record) => record.toJson()).toList(),
      }),
    );
  }
}

void _expectFields(Json data, Set<String> fields) {
  if (data.length != fields.length ||
      data.keys.any((field) => !fields.contains(field))) {
    throw const FormatException('Unknown regeneration attempt fields.');
  }
}

String _requiredString(Json data, String field, {int? maximumLength}) {
  if (!data.containsKey(field)) {
    throw FormatException('Missing regeneration field: $field');
  }
  final value = data[field];
  if (value is! String ||
      value.isEmpty ||
      (maximumLength != null && value.length > maximumLength)) {
    throw FormatException('Invalid regeneration field: $field');
  }
  return value;
}

bool _isTimestamp(String value) {
  final pattern = RegExp(
    r'^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$',
  );
  if (!pattern.hasMatch(value)) return false;
  try {
    DateTime.parse(value);
    return true;
  } on FormatException {
    return false;
  }
}
