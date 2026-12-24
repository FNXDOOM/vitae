import 'dart:async';

import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/data/regeneration_attempt_store.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';

const server = 'https://dossier.example';
const revision = '2026-12-19T12:34:56.123Z';

RegenerationAttemptRecord attempt(
  Device device,
  String idempotencyKey, {
  String applicationId = 'app-1',
  String? jobId,
  RegenerationAttemptPhase phase = RegenerationAttemptPhase.starting,
}) => RegenerationAttemptRecord(
  scope: RegenerationAttemptScope.fromDevice(
    device,
    'p1',
    applicationId,
    RegenerationKind.resume,
    'summary:1',
  ),
  expectedDocumentRevision: revision,
  idempotencyKey: idempotencyKey,
  jobId: jobId,
  phase: phase,
);

class BarrierStorage extends FlutterSecureStorage {
  BarrierStorage({required this.blockReads});

  final bool blockReads;
  final events = <String>[];
  final bothReads = Completer<void>();
  String? value;
  var reads = 0;

  @override
  Future<String?> read({
    required String key,
    AppleOptions? iOptions,
    AndroidOptions? aOptions,
    LinuxOptions? lOptions,
    WebOptions? webOptions,
    AppleOptions? mOptions,
    WindowsOptions? wOptions,
  }) async {
    reads += 1;
    events.add('read');
    final snapshot = value;
    if (blockReads) {
      if (reads == 2 && !bothReads.isCompleted) bothReads.complete();
      await bothReads.future.timeout(const Duration(seconds: 2));
    }
    return snapshot;
  }

  @override
  Future<void> write({
    required String key,
    required String? value,
    AppleOptions? iOptions,
    AndroidOptions? aOptions,
    LinuxOptions? lOptions,
    WebOptions? webOptions,
    AppleOptions? mOptions,
    WindowsOptions? wOptions,
  }) async {
    events.add('write');
    this.value = value;
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test(
    'barrier forces harmful stale reads with independent coordinators',
    () async {
      final storage = BarrierStorage(blockReads: true);
      final firstStore = RegenerationAttemptStore(
        storage: storage,
        queue: RegenerationAttemptStoreQueue(),
      );
      final secondStore = RegenerationAttemptStore(
        storage: storage,
        queue: RegenerationAttemptStoreQueue(),
      );
      final device = Device(
        Uri.parse(server),
        'device-token',
        deviceId: 'device-1',
      );

      final results = await Future.wait([
        firstStore.create(attempt(device, 'first-stable-key-123')),
        secondStore.create(attempt(device, 'second-stable-key-123')),
      ]);

      expect(storage.events.take(2), ['read', 'read']);
      expect(results[0].idempotencyKey != results[1].idempotencyKey, isTrue);
      final records = await firstStore.readAll();
      expect(records, hasLength(1));
    },
  );

  test(
    'default stores serialize reads and writes across the whole key',
    () async {
      final storage = BarrierStorage(blockReads: false);
      final firstStore = RegenerationAttemptStore(storage: storage);
      final secondStore = RegenerationAttemptStore(storage: storage);
      final device = Device(
        Uri.parse(server),
        'device-token',
        deviceId: 'device-1',
      );

      final results = await Future.wait([
        firstStore.create(attempt(device, 'first-stable-key-123')),
        secondStore.create(attempt(device, 'second-stable-key-123')),
      ]);

      expect(storage.events, ['read', 'write', 'read']);
      expect(results[0].idempotencyKey == results[1].idempotencyKey, isTrue);
      final records = await firstStore.readAll();
      expect(records, hasLength(1));

      final winner = attempt(
        device,
        records.single.idempotencyKey,
        jobId: 'job-1',
        phase: RegenerationAttemptPhase.pending,
      );
      final other = attempt(
        device,
        'third-stable-key-123',
        applicationId: 'app-2',
      );
      await Future.wait([firstStore.update(winner), secondStore.create(other)]);
      final afterRace = await firstStore.readAll();
      expect(afterRace, hasLength(2));
      expect(
        afterRace
            .singleWhere((record) => record.scope.applicationId == 'app-1')
            .phase,
        RegenerationAttemptPhase.pending,
      );
      expect(
        afterRace.any((record) => record.scope.applicationId == 'app-2'),
        isTrue,
      );
    },
  );
}
