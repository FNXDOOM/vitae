import 'dart:convert';

import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/data/regeneration_attempt_store.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';

const server = 'https://dossier.example';
const revision = '2026-12-19T12:34:56.123Z';
const key = 'stable-key-for-regeneration';
late RegenerationAttemptStoreQueue regenerationQueue;

RegenerationAttemptStore newStore({FlutterSecureStorage? storage}) =>
    RegenerationAttemptStore(storage: storage, queue: regenerationQueue);

RegenerationAttemptRecord attempt(
  Device device, {
  String idempotencyKey = key,
  String? jobId,
  RegenerationAttemptPhase phase = RegenerationAttemptPhase.starting,
  String profileId = 'p1',
  String applicationId = 'app-1',
  RegenerationKind kind = RegenerationKind.resume,
  String unitId = 'summary:1',
  String expectedRevision = revision,
}) => RegenerationAttemptRecord(
  scope: RegenerationAttemptScope.fromDevice(
    device,
    profileId,
    applicationId,
    kind,
    unitId,
  ),
  expectedDocumentRevision: expectedRevision,
  idempotencyKey: idempotencyKey,
  jobId: jobId,
  phase: phase,
);

RegenerationProjection doneProjection([String jobId = 'job-1']) =>
    RegenerationProjection(
      jobId: jobId,
      status: RegenerationJobStatus.done,
      step: null,
      error: null,
      jobRevision: '2026-12-19T12:35:56.123Z',
      retryable: false,
      outcomeUnknown: false,
      documentRevision: revision,
      currentLatestVersion: null,
      outcome: RegenerationOutcome.rewritten,
    );

RegenerationProjection failedProjection([String jobId = 'job-1']) =>
    RegenerationProjection(
      jobId: jobId,
      status: RegenerationJobStatus.failed,
      step: null,
      error: 'Failed',
      jobRevision: '2026-12-19T12:35:56.123Z',
      retryable: false,
      outcomeUnknown: false,
      documentRevision: revision,
      currentLatestVersion: null,
      outcome: null,
    );

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUp(() {
    FlutterSecureStorage.setMockInitialValues({});
    regenerationQueue = RegenerationAttemptStoreQueue();
  });

  test(
    'saved checks require the same pending revision and a current viewer',
    () async {
      final device = Device(Uri.parse(server), 'device-token');
      final store = newStore();
      final pending = attempt(
        device,
        jobId: 'job-1',
        phase: RegenerationAttemptPhase.pending,
      );
      await store.create(pending);
      final stale = attempt(
        device,
        jobId: 'job-1',
        phase: RegenerationAttemptPhase.pending,
        expectedRevision: '2026-12-19T12:34:55.123Z',
      );
      await expectLater(
        store.reconcilePending(
          stale,
          isCurrent: () => true,
          projection: doneProjection(),
        ),
        throwsStateError,
      );
      await expectLater(
        store.reconcilePending(
          pending,
          isCurrent: () => false,
          projection: doneProjection(),
        ),
        throwsStateError,
      );
      await expectLater(
        store.reconcilePending(
          pending,
          isCurrent: () => true,
          projection: doneProjection('job-2'),
        ),
        throwsStateError,
      );
      expect((await store.readAll()).single.toJson(), pending.toJson());
      await store.reconcilePending(
        pending,
        isCurrent: () => true,
        ambiguous: true,
      );
      await expectLater(
        store.reconcilePending(
          pending,
          isCurrent: () => true,
          projection: doneProjection(),
        ),
        throwsStateError,
      );
      expect(
        (await store.readAll()).single.phase,
        RegenerationAttemptPhase.ambiguous,
      );
    },
  );

  test(
    'durable round trip preserves scope and fences keys without secrets',
    () async {
      final device = Device(
        Uri.parse(server),
        'device-token',
        deviceId: 'device-1',
      );
      final starting = attempt(device);
      final firstStore = newStore();
      final created = await firstStore.create(starting);
      expect(created.idempotencyKey == key, isTrue);

      final raw = await FlutterSecureStorage().read(
        key: RegenerationAttemptStore.storageKey,
      );
      expect(raw, isNotNull);
      expect(raw!.contains('device-token'), isFalse);
      expect(raw.contains('Sensitive document text'), isFalse);
      expect(raw.contains('"token"'), isFalse);
      expect(raw.contains('"text"'), isFalse);
      expect(raw.contains('"from"'), isFalse);

      final secondStore = newStore();
      final restored = await secondStore.readAll();
      expect(restored, hasLength(1));
      expect(restored.single.scope.sameScope(starting.scope), isTrue);
      expect(restored.single.phase, RegenerationAttemptPhase.starting);
      expect(() => restored.add(starting), throwsUnsupportedError);

      final conflicting = await secondStore.create(
        attempt(device, idempotencyKey: 'another-stable-key-123'),
      );
      expect(conflicting.idempotencyKey == key, isTrue);
      expect(await secondStore.readAll(), hasLength(1));

      final pending = attempt(
        device,
        jobId: 'job-1',
        phase: RegenerationAttemptPhase.pending,
      );
      await secondStore.update(pending);
      expect(
        (await secondStore.readAll()).single.phase,
        RegenerationAttemptPhase.pending,
      );

      await expectLater(
        secondStore.clear(
          attempt(
            device,
            idempotencyKey: 'different-stable-key-123',
            jobId: 'job-1',
            phase: RegenerationAttemptPhase.pending,
          ),
          doneProjection(),
        ),
        throwsStateError,
      );
      expect(
        (await secondStore.readAll()).single.idempotencyKey == key,
        isTrue,
      );

      await secondStore.clear(pending, doneProjection());
      expect(await secondStore.readAll(), isEmpty);
    },
  );

  test('unknown secret fields and inconsistent phases fail closed', () async {
    final device = Device(
      Uri.parse(server),
      'device-token',
      deviceId: 'device-1',
    );
    final valid = attempt(device).toJson();
    final storage = FlutterSecureStorage();
    final store = newStore(storage: storage);

    final withToken = {
      'version': 1,
      'attempts': [
        {...valid, 'token': 'must-not-be-read'},
      ],
    };
    await storage.write(
      key: RegenerationAttemptStore.storageKey,
      value: jsonEncode(withToken),
    );
    await expectLater(store.readAll(), throwsFormatException);

    final withText = {
      'version': 1,
      'attempts': [
        {...valid, 'text': 'must-not-be-read'},
      ],
    };
    await storage.write(
      key: RegenerationAttemptStore.storageKey,
      value: jsonEncode(withText),
    );
    await expectLater(store.readAll(), throwsFormatException);

    for (final record in [
      {...valid, 'phase': 'pending', 'jobId': null},
      {...valid, 'phase': 'starting', 'jobId': 'job-1'},
      {...valid, 'phase': 'retry'},
    ]) {
      await storage.write(
        key: RegenerationAttemptStore.storageKey,
        value: jsonEncode({
          'version': 1,
          'attempts': [record],
        }),
      );
      await expectLater(store.readAll(), throwsFormatException);
    }
  });

  test('malformed writes are rejected without poisoning storage', () async {
    final device = Device(
      Uri.parse(server),
      'device-token',
      deviceId: 'device-1',
    );
    final store = newStore();
    await store.create(attempt(device));
    final invalidRecords = [
      attempt(device, phase: RegenerationAttemptPhase.pending),
      attempt(device, phase: RegenerationAttemptPhase.failed),
      attempt(device, jobId: 'job-1'),
      attempt(device, jobId: '', phase: RegenerationAttemptPhase.pending),
      attempt(device, idempotencyKey: 'short'),
      attempt(device, expectedRevision: 'yesterday'),
    ];

    for (final record in invalidRecords) {
      await expectLater(store.update(record), throwsStateError);
      expect(
        (await store.readAll()).single.phase,
        RegenerationAttemptPhase.starting,
      );
    }
    expect(() => invalidRecords.first.toJson(), throwsStateError);
    await expectLater(
      store.create(
        attempt(
          device,
          applicationId: 'app-2',
          phase: RegenerationAttemptPhase.pending,
        ),
      ),
      throwsStateError,
    );
    expect(await store.readAll(), hasLength(1));
  });

  test(
    'stale pending writes and unconfirmed clears cannot undo quarantine',
    () async {
      final device = Device(
        Uri.parse(server),
        'device-token',
        deviceId: 'device-1',
      );
      final store = newStore();
      await store.create(attempt(device));
      final pending = attempt(
        device,
        jobId: 'job-1',
        phase: RegenerationAttemptPhase.pending,
      );
      await store.update(pending);

      await expectLater(
        store.clear(pending, failedProjection()),
        throwsStateError,
      );
      expect(
        (await store.readAll()).single.phase,
        RegenerationAttemptPhase.pending,
      );

      await store.update(
        attempt(device, jobId: 'job-1', phase: RegenerationAttemptPhase.failed),
      );
      await expectLater(store.update(pending), throwsStateError);
      await expectLater(
        store.clear(pending, doneProjection()),
        throwsStateError,
      );
      expect(
        (await store.readAll()).single.phase,
        RegenerationAttemptPhase.failed,
      );

      FlutterSecureStorage.setMockInitialValues({});
      await store.create(attempt(device));
      await store.update(
        attempt(device, phase: RegenerationAttemptPhase.ambiguous),
      );
      await expectLater(store.update(pending), throwsStateError);
      await expectLater(
        store.clear(pending, doneProjection()),
        throwsStateError,
      );
      expect(
        (await store.readAll()).single.phase,
        RegenerationAttemptPhase.ambiguous,
      );
    },
  );
}
