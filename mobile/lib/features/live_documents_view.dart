import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/foundation.dart' show kIsWeb;
import 'pdf_proof.dart';
import 'draft_appearance.dart';
import 'document_history.dart';
import 'document_chat.dart';
import 'resume_sections.dart';

import '../data/demo_data.dart';
import '../data/live_api.dart';
import '../data/pdf_style_store.dart';
import '../data/regeneration_attempt_store.dart';
import '../design/tokens.dart';
import '../design/widgets.dart';

class LiveDocumentsView extends StatefulWidget {
  const LiveDocumentsView({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.applicationId,
    required this.enabled,
    this.writeRevision,
    this.parts = false,
    this.undoRewrite = false,
    this.undoEmailRewrite = false,
    this.restoreGroup = false,
    this.chat = false,
    this.undoMessage = false,
    this.refineUnit = false,
    this.refineEmail = false,
    this.emailAIStatus = false,
    this.writeEmail = false,
    this.emailWritingStatus = false,
    this.generateRevision,
    this.pdf = false,
    this.styles = false,
    this.appearance = false,
    this.changeAppearance = false,
    this.sections = false,
    this.sentCopy = false,
    this.changeSections = false,
    this.addSection = false,
    this.createSection = false,
    this.addItem = false,
    this.entries = noDraftEntries,
    this.draftName = 'Draft résumé',
    this.pdfOutput = const PdfOutput(),
    this.gmail = false,
    this.calendar = false,
    this.refineRevision,
    this.onRestore,
    this.regenerationEnabled = false,
    this.regenerationStatusEnabled = true,
    this.documentAIStatusEnabled = true,
    this.documentAILookup = false,
    this.askRevision,
    this.refineSetRevision,
    this.refineSetStatus = false,
    this.postingRevision,
    this.isScopeCurrent,
    this.regenerationStore,
  });

  final LiveApi api;
  final Device device;
  final String profile;
  final String applicationId;
  final bool enabled;
  final String? writeRevision;
  final bool parts;
  final bool undoRewrite;
  final bool undoEmailRewrite;
  final bool restoreGroup;
  final bool chat, undoMessage;
  final bool refineUnit;
  final bool refineEmail;
  final bool emailAIStatus;
  final bool writeEmail, emailWritingStatus;
  final String? generateRevision;
  final bool pdf;
  final bool styles;
  final bool appearance, changeAppearance;
  final bool sections, changeSections, addSection, createSection, addItem;
  final bool sentCopy;
  final DraftEntryAccess entries;
  final String draftName;
  final PdfOutput pdfOutput;
  final bool gmail;
  final bool calendar;
  final String? refineRevision;
  final VoidCallback? onRestore;

  /// The session computes this with the device writability check. Document
  /// reads are a separate capability and never enable regeneration.
  final bool regenerationEnabled;
  // Older servers supported status reads without advertising a separate flag.
  final bool regenerationStatusEnabled;
  final bool documentAIStatusEnabled;
  final bool documentAILookup;
  final String? askRevision, postingRevision;
  final String? refineSetRevision;
  final bool refineSetStatus;

  /// Revalidates the owning route's scope before starts and async completions.
  final bool Function()? isScopeCurrent;
  final RegenerationAttemptStore? regenerationStore;

  @override
  State<LiveDocumentsView> createState() => _LiveDocumentsViewState();
}

class _LiveDocumentsViewState extends State<LiveDocumentsView> {
  static const _pollDelays = [
    Duration(milliseconds: 500),
    Duration(seconds: 1),
    Duration(seconds: 2),
    Duration(seconds: 4),
  ];
  static const _maximumPolls = 40;

  Future<List<DocumentSummary>> _documentsFuture = Future.value(
    const <DocumentSummary>[],
  );
  final _detailFutures = <DocumentKind, Future<DocumentDetail>>{};
  final _versionsFutures = <DocumentKind, Future<List<VersionSummary>>>{};
  final _versionFutures = <String, Future<VersionDetail>>{};
  final _expandedDocuments = <DocumentKind>{};
  DocumentKind? _reopenAfterChange;
  final _expandedVersions = <DocumentKind, Set<String>>{};
  final _regenerationStates = <String, _RegenerationState>{};
  final _savedPending = <String, RegenerationAttemptRecord>{};
  bool _restoring = false;
  _RegenerationAttempt? _activeRegeneration;
  late RegenerationAttemptStore _attemptStore;
  bool _regenerationStoreBlocked = false;
  int _scopeGeneration = 0;
  _ManualChange? _manual;
  RegenerationAttemptRecord? _whole;
  bool _wholeBusy = false;
  String? _wholeMessage;
  bool _reading = false;
  Completer<void>? _preview;

  void _invalidatePreview() {
    _preview?.complete();
    _preview = null;
  }

  String get _scopeKey =>
      '$_scopeGeneration|${widget.api.hashCode}|${widget.device.hashCode}|${widget.profile}|${widget.applicationId}';

  String _versionKey(DocumentKind kind, String versionId) =>
      '${kind.wireName}|$versionId';

  String _regenerationKey(DocumentKind kind, String unitId) =>
      '${kind.wireName}|$unitId';

  @override
  void initState() {
    super.initState();
    _attemptStore = widget.regenerationStore ?? RegenerationAttemptStore();
    if (widget.enabled) {
      _documentsFuture = _loadDocuments();
      unawaited(_restoreRegeneration());
    }
  }

  @override
  void didUpdateWidget(covariant LiveDocumentsView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.pdf != widget.pdf ||
        !(oldWidget.isScopeCurrent?.call() ?? true)) {
      _invalidatePreview();
    }
    final storeChanged =
        oldWidget.regenerationStore != widget.regenerationStore;
    if (storeChanged) {
      _attemptStore = widget.regenerationStore ?? RegenerationAttemptStore();
    }
    final scopeChanged =
        storeChanged ||
        oldWidget.api != widget.api ||
        oldWidget.device != widget.device ||
        oldWidget.profile != widget.profile ||
        oldWidget.applicationId != widget.applicationId ||
        oldWidget.writeRevision != widget.writeRevision ||
        oldWidget.parts != widget.parts ||
        oldWidget.undoRewrite != widget.undoRewrite ||
        oldWidget.undoEmailRewrite != widget.undoEmailRewrite ||
        oldWidget.restoreGroup != widget.restoreGroup ||
        oldWidget.chat != widget.chat ||
        oldWidget.undoMessage != widget.undoMessage ||
        oldWidget.refineUnit != widget.refineUnit ||
        oldWidget.refineEmail != widget.refineEmail ||
        oldWidget.emailAIStatus != widget.emailAIStatus ||
        oldWidget.writeEmail != widget.writeEmail ||
        oldWidget.emailWritingStatus != widget.emailWritingStatus ||
        oldWidget.generateRevision != widget.generateRevision ||
        oldWidget.refineRevision != widget.refineRevision ||
        oldWidget.enabled != widget.enabled ||
        oldWidget.documentAIStatusEnabled != widget.documentAIStatusEnabled ||
        oldWidget.documentAILookup != widget.documentAILookup ||
        oldWidget.askRevision != widget.askRevision ||
        oldWidget.refineSetRevision != widget.refineSetRevision ||
        oldWidget.refineSetStatus != widget.refineSetStatus ||
        oldWidget.postingRevision != widget.postingRevision ||
        oldWidget.regenerationStatusEnabled !=
            widget.regenerationStatusEnabled ||
        oldWidget.regenerationEnabled != widget.regenerationEnabled;
    if (!scopeChanged) return;
    // A successful draft change also advances the application revision.
    // Keep the open document visible, but discard all old content and edits.
    final refreshed = _reopenAfterChange;
    _reopenAfterChange = null;
    final reopen =
        refreshed != null &&
        _expandedDocuments.contains(refreshed) &&
        widget.enabled &&
        identical(oldWidget.api, widget.api) &&
        identical(oldWidget.device, widget.device) &&
        oldWidget.profile == widget.profile &&
        oldWidget.applicationId == widget.applicationId &&
        (oldWidget.refineRevision != widget.refineRevision ||
            oldWidget.generateRevision != widget.generateRevision ||
            oldWidget.writeRevision != widget.writeRevision);
    _cancelRegeneration();
    _regenerationStoreBlocked = false;
    final documents = widget.enabled
        ? _loadDocuments()
        : Future.value(const <DocumentSummary>[]);
    setState(() {
      _detailFutures.clear();
      _versionsFutures.clear();
      _versionFutures.clear();
      _expandedDocuments.clear();
      _expandedVersions.clear();
      if (reopen) {
        _expandedDocuments.add(refreshed);
        _ensureDetail(refreshed);
      }
      _documentsFuture = documents;
    });
    if (widget.enabled) {
      unawaited(_restoreRegeneration());
    }
  }

  @override
  void dispose() {
    _cancelRegeneration();
    super.dispose();
  }

  void _cancelRegeneration() {
    _invalidatePreview();
    _scopeGeneration += 1;
    _manual = null;
    _whole = null;
    _wholeBusy = false;
    _reading = false;
    _wholeMessage = null;
    final attempt = _activeRegeneration;
    attempt?.active = false;
    attempt?.timer?.cancel();
    attempt?.timer = null;
    _activeRegeneration = null;
    _regenerationStates.clear();
    _savedPending.clear();
    _restoring = false;
  }

  bool _isCurrent(_RegenerationAttempt attempt) =>
      mounted &&
      attempt.active &&
      attempt.generation == _scopeGeneration &&
      identical(attempt.api, widget.api) &&
      identical(attempt.device, widget.device) &&
      attempt.profile == widget.profile &&
      attempt.applicationId == widget.applicationId &&
      widget.enabled &&
      (attempt.statusOnly
          ? widget.regenerationStatusEnabled
          : widget.regenerationEnabled) &&
      (widget.isScopeCurrent?.call() ?? true);

  Future<List<DocumentSummary>> _loadDocuments() => _track(
    widget.api.documents(widget.device, widget.profile, widget.applicationId),
  );

  Future<DocumentDetail> _loadDetail(DocumentKind kind) => _track(
    widget.api.document(
      widget.device,
      widget.profile,
      widget.applicationId,
      kind,
      parts: _canArrange(kind),
      undo: _canUndoRewrite(kind) || _canUndoEmail(kind),
    ),
  );

  Future<List<VersionSummary>> _loadVersions(DocumentKind kind) => _track(
    widget.api.versions(
      widget.device,
      widget.profile,
      widget.applicationId,
      kind,
    ),
  );

  Future<VersionDetail> _loadVersion(DocumentKind kind, String versionId) =>
      _track(
        widget.api.version(
          widget.device,
          widget.profile,
          widget.applicationId,
          kind,
          versionId,
        ),
      );

  Future<T> _track<T>(Future<T> future) {
    // An expansion callback can finish before its FutureBuilder subscribes.
    // Handle that early error without changing the result sent to subscribers.
    future.ignore();
    return future;
  }

  void _ensureDetail(DocumentKind kind) {
    if (_detailFutures.containsKey(kind)) return;
    _detailFutures[kind] = _loadDetail(kind);
    _versionsFutures[kind] = _loadVersions(kind);
  }

  void _retryDetail(DocumentKind kind) {
    if (_manual?.kind != kind || _manual?.version != null) {
      _detailFutures[kind] = _loadDetail(kind);
    }
    _versionsFutures[kind] = _loadVersions(kind);
  }

  void _ensureVersion(DocumentKind kind, String versionId) {
    final key = _versionKey(kind, versionId);
    if (_versionFutures.containsKey(key)) return;
    _versionFutures[key] = _loadVersion(kind, versionId);
  }

  bool _isRestoreCurrent(
    int generation,
    Device device,
    String profile,
    String applicationId,
  ) =>
      mounted &&
      generation == _scopeGeneration &&
      identical(device, widget.device) &&
      profile == widget.profile &&
      applicationId == widget.applicationId &&
      widget.enabled &&
      (widget.isScopeCurrent?.call() ?? true);

  DocumentKind _documentKind(RegenerationKind kind) => switch (kind) {
    RegenerationKind.question ||
    RegenerationKind.documentSet ||
    RegenerationKind.message ||
    RegenerationKind.requirements ||
    RegenerationKind.interview => throw StateError(
      'This request has no single document.',
    ),
    RegenerationKind.resume => DocumentKind.resume,
    RegenerationKind.email => DocumentKind.email,
    RegenerationKind.coverLetter => DocumentKind.coverLetter,
  };

  RegenerationAttemptRecord _recordForAttempt(
    _RegenerationAttempt attempt,
    RegenerationAttemptPhase phase, {
    required String? jobId,
  }) => RegenerationAttemptRecord(
    scope: RegenerationAttemptScope.fromDevice(
      attempt.device,
      attempt.profile,
      attempt.applicationId,
      attempt.kind,
      attempt.unitId,
    ),
    expectedDocumentRevision: attempt.expectedDocumentRevision,
    idempotencyKey: attempt.idempotencyKey,
    jobId: jobId,
    phase: phase,
  );

  _RegenerationState _stateForRecord(RegenerationAttemptRecord record) {
    switch (record.phase) {
      case RegenerationAttemptPhase.starting:
        return const _RegenerationState(
          _RegenerationPhase.ambiguous,
          'Regeneration start is ambiguous. Check the saved document or web app before trying again.',
        );
      case RegenerationAttemptPhase.pending:
        if (!widget.regenerationStatusEnabled) {
          return const _RegenerationState(
            _RegenerationPhase.pending,
            'Status checks are disabled. Your pending rewrite is saved on this device.',
          );
        }
        return const _RegenerationState(
          _RegenerationPhase.pending,
          'Check whether your previous regeneration finished.',
        );
      case RegenerationAttemptPhase.ambiguous:
        return const _RegenerationState(
          _RegenerationPhase.ambiguous,
          'Regeneration outcome is ambiguous. Check the saved document or web app before making another change.',
        );
      case RegenerationAttemptPhase.failed:
        return const _RegenerationState(
          _RegenerationPhase.failed,
          'Regeneration failed. Check the saved document or web app before making another change.',
        );
    }
  }

  void _applyRestoredRecords(List<RegenerationAttemptRecord> records) {
    if (records.isEmpty) return;
    setState(() {
      for (final record in records) {
        final kind = _documentKind(record.scope.kind);
        final key = _regenerationKey(kind, record.scope.unitId);
        _regenerationStates[key] = _stateForRecord(record);
        if (record.phase == RegenerationAttemptPhase.pending) {
          _savedPending[key] = record;
        }
      }
    });
  }

  Future<void> _restoreRegeneration() async {
    _restoring = true;
    final generation = _scopeGeneration;
    final device = widget.device;
    final profile = widget.profile;
    final applicationId = widget.applicationId;
    List<RegenerationAttemptRecord> records;
    RegenerationAttemptRecord? whole;
    try {
      final documents = await _attemptStore
          .forDocuments(
            device: device,
            profile: profile,
            application: applicationId,
          )
          .readAll();
      whole = documents
          .where((r) => r.scope.matchesDevice(device, profile, applicationId))
          .firstOrNull;
      records = device.browser ? const [] : await _attemptStore.readAll();
    } on Object {
      if (_activeRegeneration == null &&
          _isRestoreCurrent(generation, device, profile, applicationId)) {
        setState(() {
          _restoring = false;
          _regenerationStoreBlocked = true;
        });
      }
      return;
    }
    if (!_isRestoreCurrent(generation, device, profile, applicationId) ||
        _activeRegeneration != null) {
      return;
    }
    final scoped = records
        .where(
          (record) =>
              record.scope.matchesDevice(device, profile, applicationId),
        )
        .toList();
    setState(() {
      _restoring = false;
      _whole = whole;
    });
    _applyRestoredRecords(scoped);
  }

  bool get _hasAmbiguousRegeneration =>
      _wholeBusy ||
      _whole != null ||
      _restoring ||
      _savedPending.isNotEmpty ||
      _regenerationStoreBlocked ||
      _regenerationStates.values.any(
        (state) => state.phase == _RegenerationPhase.ambiguous,
      );

  Future<void> _checkSaved(RegenerationAttemptRecord record) async {
    final scope = record.scope;
    final kind = _documentKind(scope.kind);
    final key = _regenerationKey(kind, scope.unitId);
    final jobId = record.jobId;
    if (jobId == null ||
        !widget.regenerationStatusEnabled ||
        _manual != null ||
        _activeRegeneration != null ||
        _regenerationStoreBlocked ||
        !identical(_savedPending[key], record) ||
        !scope.matchesDevice(
          widget.device,
          widget.profile,
          widget.applicationId,
        ) ||
        !widget.enabled ||
        widget.isScopeCurrent?.call() == false) {
      return;
    }
    final attempt = _RegenerationAttempt(
      generation: _scopeGeneration,
      api: widget.api,
      device: widget.device,
      profile: widget.profile,
      applicationId: widget.applicationId,
      documentKind: kind,
      kind: scope.kind,
      unitId: scope.unitId,
      stateKey: key,
      expectedDocumentRevision: record.expectedDocumentRevision,
      idempotencyKey: record.idempotencyKey,
      statusOnly: true,
    )..jobId = jobId;
    setState(() {
      _activeRegeneration = attempt;
      _regenerationStates[key] = const _RegenerationState(
        _RegenerationPhase.checking,
        'Checking regeneration status…',
      );
    });
    bool current() =>
        _isCurrent(attempt) && identical(_activeRegeneration, attempt);
    final store = _attemptStore;
    RegenerationProjection? result;
    var ambiguous = false;
    var accessDenied = false;
    try {
      await store.reconcilePending(record, isCurrent: current);
      if (!current()) return;
      try {
        result = await attempt.api.getRegenerationStatus(
          attempt.device,
          attempt.profile,
          attempt.applicationId,
          attempt.kind,
          attempt.unitId,
          jobId,
        );
        ambiguous =
            result.retryable ||
            result.outcomeUnknown ||
            (result.status != RegenerationJobStatus.failed &&
                result.error != null);
      } on LiveError catch (error) {
        accessDenied = error.status == 401 || error.status == 403;
        ambiguous =
            !accessDenied &&
            error.status != 429 &&
            error.status > 0 &&
            error.status < 500;
      } on FormatException {
        ambiguous = true;
      } on TypeError {
        ambiguous = true;
      } on Exception {
        // A transport failure leaves the saved job available for a later tap.
      }
      if (!current()) return;
      await store.reconcilePending(
        record,
        isCurrent: current,
        projection: result,
        ambiguous: ambiguous,
      );
    } on Object {
      if (!current()) return;
      _savedPending.remove(key);
      _finishRegeneration(
        attempt,
        _RegenerationPhase.ambiguous,
        'Could not verify the saved attempt. Reopen the document to refresh.',
      );
      return;
    }
    if (!current()) return;
    if (accessDenied || ambiguous) {
      _savedPending.remove(key);
      _finishRegeneration(
        attempt,
        _RegenerationPhase.ambiguous,
        accessDenied
            ? 'Access denied. Check your connection and permissions.'
            : 'The outcome is unknown. Check the saved document or web app.',
      );
    } else if (result == null ||
        result.status == RegenerationJobStatus.queued ||
        result.status == RegenerationJobStatus.running) {
      _finishRegeneration(
        attempt,
        _RegenerationPhase.pending,
        switch (result?.status) {
          RegenerationJobStatus.queued => 'Regeneration queued.',
          RegenerationJobStatus.running => 'Regeneration running.',
          _ => 'Status unavailable. Check again later.',
        },
      );
    } else if (result.isConfirmedSuccess) {
      _savedPending.remove(key);
      _refreshAfterSuccess(attempt, result);
    } else {
      _savedPending.remove(key);
      _finishRegeneration(
        attempt,
        _RegenerationPhase.failed,
        'Regeneration failed. Showing the last confirmed document.',
      );
    }
  }

  void _startRegeneration(DocumentDetail detail, DocumentUnit unit) {
    final kind = RegenerationKind.fromDocumentKind(detail.kind);
    if (kind == null ||
        _manual != null ||
        !widget.enabled ||
        !widget.regenerationEnabled ||
        widget.isScopeCurrent?.call() == false ||
        _activeRegeneration != null ||
        _hasAmbiguousRegeneration ||
        _regenerationStates[_regenerationKey(detail.kind, unit.id)]?.phase ==
            _RegenerationPhase.failed ||
        !kind.allowsUnit(unit.id) ||
        detail.units == null ||
        !detail.units!.any((persisted) => persisted.id == unit.id)) {
      return;
    }
    final attempt = _RegenerationAttempt(
      generation: _scopeGeneration,
      api: widget.api,
      device: widget.device,
      profile: widget.profile,
      applicationId: widget.applicationId,
      documentKind: detail.kind,
      kind: kind,
      unitId: unit.id,
      stateKey: _regenerationKey(detail.kind, unit.id),
      expectedDocumentRevision: detail.revision,
      idempotencyKey: draftKey(),
    );
    setState(() {
      _activeRegeneration = attempt;
      _regenerationStates[attempt.stateKey] = const _RegenerationState(
        _RegenerationPhase.starting,
        'Starting regeneration…',
      );
    });
    unawaited(_runStart(attempt));
  }

  Future<void> _runStart(_RegenerationAttempt attempt) async {
    RegenerationAttemptRecord stored;
    try {
      stored = await _attemptStore.create(
        _recordForAttempt(
          attempt,
          RegenerationAttemptPhase.starting,
          jobId: null,
        ),
      );
    } on Object {
      if (!_isCurrent(attempt)) return;
      _finishRegeneration(
        attempt,
        _RegenerationPhase.ambiguous,
        'Regeneration start is ambiguous. Check the saved document before trying again.',
      );
      return;
    }
    if (!_isCurrent(attempt)) return;
    if (stored.idempotencyKey != attempt.idempotencyKey ||
        stored.phase != RegenerationAttemptPhase.starting ||
        stored.jobId != null) {
      attempt.active = false;
      if (identical(_activeRegeneration, attempt)) {
        _activeRegeneration = null;
      }
      _applyRestoredRecords([stored]);
      return;
    }

    RegenerationProjection projection;
    try {
      projection = await attempt.api.startRegeneration(
        attempt.device,
        attempt.profile,
        attempt.applicationId,
        attempt.kind,
        attempt.unitId,
        attempt.expectedDocumentRevision,
        attempt.idempotencyKey,
      );
    } catch (_) {
      await _failRegeneration(
        attempt,
        _RegenerationPhase.ambiguous,
        'Regeneration start is ambiguous. Check the saved document before trying again.',
      );
      return;
    }
    if (!_isCurrent(attempt)) return;
    attempt.jobId = projection.jobId;
    await _acceptProjection(attempt, projection);
  }

  Future<void> _failRegeneration(
    _RegenerationAttempt attempt,
    _RegenerationPhase phase,
    String message,
  ) async {
    if (!_isCurrent(attempt)) return;
    try {
      await _attemptStore.update(
        _recordForAttempt(
          attempt,
          phase == _RegenerationPhase.failed
              ? RegenerationAttemptPhase.failed
              : RegenerationAttemptPhase.ambiguous,
          jobId: attempt.jobId,
        ),
      );
    } on Object {
      // The previous durable state remains quarantined if this write fails.
    }
    if (!_isCurrent(attempt)) return;
    _finishRegeneration(attempt, phase, message);
  }

  Future<void> _pollStatus(_RegenerationAttempt attempt) async {
    final jobId = attempt.jobId;
    if (jobId == null || !_isCurrent(attempt)) return;
    RegenerationProjection projection;
    try {
      projection = await attempt.api.getRegenerationStatus(
        attempt.device,
        attempt.profile,
        attempt.applicationId,
        attempt.kind,
        attempt.unitId,
        jobId,
      );
    } catch (_) {
      await _failRegeneration(
        attempt,
        _RegenerationPhase.ambiguous,
        'Regeneration status is ambiguous. Check the saved document before trying again.',
      );
      return;
    }
    if (!_isCurrent(attempt)) return;
    await _acceptProjection(attempt, projection);
  }

  void _schedulePoll(_RegenerationAttempt attempt) {
    if (!_isCurrent(attempt)) return;
    if (attempt.pollCount >= _maximumPolls) {
      unawaited(
        _failRegeneration(
          attempt,
          _RegenerationPhase.ambiguous,
          'Regeneration status is ambiguous. Check the saved document before trying again.',
        ),
      );
      return;
    }
    final delayIndex = attempt.pollCount < _pollDelays.length
        ? attempt.pollCount
        : _pollDelays.length - 1;
    final delay = _pollDelays[delayIndex];
    attempt.pollCount += 1;
    attempt.timer?.cancel();
    attempt.timer = Timer(delay, () {
      attempt.timer = null;
      unawaited(_pollStatus(attempt));
    });
  }

  Future<void> _acceptProjection(
    _RegenerationAttempt attempt,
    RegenerationProjection projection,
  ) async {
    if (!_isCurrent(attempt) || attempt.jobId != projection.jobId) {
      await _failRegeneration(
        attempt,
        _RegenerationPhase.ambiguous,
        'Regeneration status is ambiguous. Check the saved document before trying again.',
      );
      return;
    }
    if (projection.outcomeUnknown) {
      await _failRegeneration(
        attempt,
        _RegenerationPhase.ambiguous,
        'Regeneration outcome is ambiguous. Check the saved document before making another change.',
      );
      return;
    }
    switch (projection.status) {
      case RegenerationJobStatus.queued:
      case RegenerationJobStatus.running:
        var saved = true;
        try {
          await _attemptStore.update(
            _recordForAttempt(
              attempt,
              RegenerationAttemptPhase.pending,
              jobId: attempt.jobId,
            ),
          );
        } on Object {
          saved = false;
        }
        if (!_isCurrent(attempt)) return;
        if (!saved) {
          _finishRegeneration(
            attempt,
            _RegenerationPhase.ambiguous,
            'Regeneration status is ambiguous. Check the saved document before trying again.',
          );
          return;
        }
        final queued = projection.status == RegenerationJobStatus.queued;
        setState(() {
          _regenerationStates[attempt.stateKey] = _RegenerationState(
            queued ? _RegenerationPhase.queued : _RegenerationPhase.running,
            queued ? 'Regeneration queued.' : 'Regeneration running.',
          );
        });
        _schedulePoll(attempt);
      case RegenerationJobStatus.done:
        if (projection.isConfirmedSuccess) {
          await _succeedRegeneration(attempt, projection);
        } else {
          await _failRegeneration(
            attempt,
            _RegenerationPhase.ambiguous,
            'Regeneration status is ambiguous. Check the saved document before trying again.',
          );
        }
      case RegenerationJobStatus.failed:
        await _failRegeneration(
          attempt,
          _RegenerationPhase.failed,
          'Regeneration failed. Showing the last confirmed document.',
        );
    }
  }

  void _finishRegeneration(
    _RegenerationAttempt attempt,
    _RegenerationPhase phase,
    String message,
  ) {
    if (!_isCurrent(attempt)) return;
    attempt.active = false;
    attempt.timer?.cancel();
    attempt.timer = null;
    setState(() {
      _regenerationStates[attempt.stateKey] = _RegenerationState(
        phase,
        message,
      );
      if (identical(_activeRegeneration, attempt)) {
        _activeRegeneration = null;
      }
    });
  }

  Future<void> _succeedRegeneration(
    _RegenerationAttempt attempt,
    RegenerationProjection projection,
  ) async {
    if (!_isCurrent(attempt)) return;
    try {
      await _attemptStore.clear(
        _recordForAttempt(
          attempt,
          RegenerationAttemptPhase.pending,
          jobId: attempt.jobId,
        ),
        projection,
      );
    } on Object {
      if (!_isCurrent(attempt)) return;
      _finishRegeneration(
        attempt,
        _RegenerationPhase.ambiguous,
        'Regeneration outcome could not be saved. Check the saved document or web app before making another change.',
      );
      return;
    }
    if (!_isCurrent(attempt)) return;
    _refreshAfterSuccess(attempt, projection);
  }

  void _refreshAfterSuccess(
    _RegenerationAttempt attempt,
    RegenerationProjection projection,
  ) {
    attempt.active = false;
    attempt.timer?.cancel();
    attempt.timer = null;

    final kind = attempt.documentKind;
    final changed = projection.outcome == RegenerationOutcome.changed;
    setState(() {
      _regenerationStates[attempt.stateKey] = _RegenerationState(
        changed ? _RegenerationPhase.changed : _RegenerationPhase.succeeded,
        changed
            ? 'Regeneration completed without replacing the changed part.'
            : 'Regeneration succeeded.',
      );
      if (identical(_activeRegeneration, attempt)) {
        _activeRegeneration = null;
      }
    });
    _refreshDocument(kind);
    if (!changed && widget.writeRevision != null) widget.onRestore?.call();
  }

  void _refreshDocument(DocumentKind kind) {
    _invalidatePreview();
    final detailFuture = _loadDetail(kind);
    final versionsFuture = _loadVersions(kind);
    final documentsFuture = _loadDocuments();
    final openVersionFutures = <String, Future<VersionDetail>>{};
    for (final versionId in _expandedVersions[kind] ?? const <String>{}) {
      openVersionFutures[_versionKey(kind, versionId)] = _loadVersion(
        kind,
        versionId,
      );
    }
    setState(() {
      _detailFutures[kind] = detailFuture;
      _versionsFutures[kind] = versionsFuture;
      _documentsFuture = documentsFuture;
      _versionFutures.removeWhere(
        (key, _) => key.startsWith('${kind.wireName}|'),
      );
      _versionFutures.addAll(openVersionFutures);
    });
  }

  @override
  Widget build(BuildContext context) {
    if (!widget.enabled) {
      return const EmptyState(
        title: 'Documents unavailable',
        message:
            'This server does not offer document reads. Use the web app to view documents.',
        icon: Icons.description_outlined,
      );
    }
    final draft = _manual;
    return PopScope<void>(
      canPop: draft == null,
      onPopInvokedWithResult: (didPop, _) async {
        if (didPop || draft == null || draft.saving) return;
        if (await _confirmDiscard(draft) &&
            context.mounted &&
            identical(_manual, draft)) {
          Navigator.pop(context);
        }
      },
      child: _documentList(context),
    );
  }

  Future<bool> _confirmDiscard(_ManualChange draft) async {
    if (draft.error == null && draft.text == draft.initialText) {
      return true;
    }
    return await showDialog<bool>(
          context: context,
          builder: (context) => AlertDialog(
            title: const Text('Discard this draft?'),
            content: Text(
              draft.error != null && !draft.rejected
                  ? 'The server may have saved the change. Leaving will clear this retry request.'
                  : 'Your unsaved text will be lost.',
            ),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(context, false),
                child: const Text('Keep open'),
              ),
              TextButton(
                onPressed: () => Navigator.pop(context, true),
                child: const Text('Discard'),
              ),
            ],
          ),
        ) ??
        false;
  }

  bool get _canStartAI =>
      !_hasAmbiguousRegeneration &&
      _manual == null &&
      _activeRegeneration == null &&
      widget.isScopeCurrent?.call() != false;

  bool _canCheckDocument(RegenerationAttemptRecord saved) =>
      saved.scope.kind != RegenerationKind.interview &&
      saved.scope.kind != RegenerationKind.requirements &&
      saved.scope.kind != RegenerationKind.message &&
      widget.documentAIStatusEnabled &&
      (saved.scope.kind != RegenerationKind.documentSet ||
          widget.refineSetStatus && widget.documentAILookup) &&
      (saved.scope.kind != RegenerationKind.email ||
          (saved.scope.unitId == 'writeEmail'
              ? widget.emailWritingStatus
              : widget.emailAIStatus)) &&
      (saved.scope.kind != RegenerationKind.question ||
          widget.documentAILookup) &&
      (saved.phase == RegenerationAttemptPhase.pending ||
          (saved.phase == RegenerationAttemptPhase.starting &&
              widget.documentAILookup));

  Future<void> _documentAI(
    DocumentKind? kind, {
    List<DocumentSummary>? originals,
    bool writeEmail = false,
    DocumentDetail? detail,
    DocumentUnit? target,
    RegenerationAttemptRecord? saved,
  }) async {
    final refineSet =
        originals != null || saved?.scope.kind == RegenerationKind.documentSet;
    final ask = kind == null && !refineSet;
    if (refineSet &&
        (kind != null ||
            !widget.refineSetStatus ||
            originals != null && (saved != null || originals.length < 2))) {
      return;
    }
    if (writeEmail &&
        (kind != DocumentKind.email ||
            target != null ||
            saved != null ||
            !_canWriteEmail ||
            detail != null && !_completeEmail(detail))) {
      return;
    }
    if (kind == DocumentKind.email &&
        saved == null &&
        !writeEmail &&
        (detail == null || !_canRefineEmail(detail))) {
      return;
    }
    if (kind == null &&
        (detail != null ||
            target != null ||
            !widget.documentAILookup ||
            saved == null && !widget.chat)) {
      return;
    }
    if (saved != null &&
        (saved.scope.kind == RegenerationKind.question) != ask) {
      return;
    }
    if (target != null &&
        (!widget.refineUnit ||
            kind == null ||
            detail == null ||
            !canRefineUnit(kind, target.id))) {
      return;
    }
    final revision = ask
        ? widget.askRevision
        : refineSet
        ? widget.refineSetRevision
        : detail == null || writeEmail
        ? widget.generateRevision
        : widget.refineRevision;
    if (_wholeBusy ||
        _restoring ||
        _manual != null ||
        _activeRegeneration != null ||
        (saved == null && (!_canStartAI || revision == null)) ||
        (saved != null &&
            (!identical(saved, _whole) || !_canCheckDocument(saved)))) {
      return;
    }
    final device = widget.device;
    final profile = widget.profile;
    final application = widget.applicationId;
    final generation = _scopeGeneration;
    final store = _attemptStore.forDocuments(
      device: device,
      profile: profile,
      application: application,
    );
    bool current() =>
        _isRestoreCurrent(generation, device, profile, application);
    if (!current()) return;
    String? instruction;
    if (saved == null) {
      var text = '';
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          scrollable: true,
          title: Text(
            writeEmail
                ? (detail == null
                      ? 'Write application email?'
                      : 'Rewrite application email?')
                : refineSet
                ? 'Refine drafts together?'
                : kind == null
                ? 'Ask about this job'
                : target == null
                ? '${detail == null ? "Generate" : "Refine"} ${_kindLabel(kind)}?'
                : 'Refine ${target.label}?',
          ),
          content: writeEmail
              ? Text(
                  'Your provider will receive your profile, job posting, application facts and cover letter paragraphs. '
                  '${detail == null ? "Review the recipient from the posting or linked startup." : "This replaces the subject and message. The recipient stays unchanged and the previous draft stays in history."} No email will be sent.',
                )
              : detail == null && kind != null
              ? const Text(
                  'Use your configured AI provider to write this document from your profile and the job posting.',
                )
              : Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if (ask)
                      const Text(
                        'Your provider will receive your question, profile, job posting, application facts and up to 10 earlier messages. Private notes stay out. No document will change.',
                      ),
                    if (originals != null)
                      Text(
                        'Your provider will receive these drafts: ${originals.map((d) => _kindLabel(d.kind)).join(", ")}. It will also receive your instructions, profile, job details, application facts and up to 10 earlier messages. Review the changes in Document conversation. No email will be sent.',
                      ),
                    if (target != null)
                      const Text(
                        "Your AI provider will receive this part, your profile and job details. Only this part can change.",
                      ),
                    if (kind == DocumentKind.email)
                      Text(
                        target == null
                            ? 'Your provider will receive the subject, message, profile, job details and instructions. The recipient stays unchanged. No email will be sent.'
                            : 'The recipient stays unchanged. No email will be sent.',
                      ),
                    if (kind != null &&
                        target == null &&
                        kind != DocumentKind.email)
                      const Text(
                        'Your provider will receive the document, profile, job details and instructions to revise this draft.',
                      ),
                    TextField(
                      autofocus: true,
                      maxLength: 2000,
                      maxLines: 4,
                      decoration: InputDecoration(
                        labelText: ask
                            ? 'Your question'
                            : 'What should change?',
                      ),
                      onChanged: (value) => text = value.trim(),
                    ),
                  ],
                ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Cancel'),
            ),
            TextButton(
              onPressed: () => Navigator.pop(context, true),
              child: Text(ask ? 'Ask' : 'Start'),
            ),
          ],
        ),
      );
      if (confirmed != true || !current() || !_canStartAI) return;
      if (!writeEmail && (detail != null || kind == null)) {
        if (text.isEmpty) {
          setState(
            () => _wholeMessage = ask
                ? 'Enter a question first.'
                : 'Describe the changes before starting.',
          );
          return;
        }
        instruction = text;
      }
    }
    final record =
        saved ??
        RegenerationAttemptRecord(
          scope: RegenerationAttemptScope.fromDevice(
            device,
            profile,
            application,
            refineSet
                ? RegenerationKind.documentSet
                : kind == null
                ? RegenerationKind.question
                : kind == DocumentKind.email
                ? RegenerationKind.email
                : RegenerationKind.fromDocumentKind(kind)!,
            refineSet
                ? 'refineSet'
                : writeEmail
                ? 'writeEmail'
                : ask
                ? 'ask'
                : detail == null
                ? 'generate'
                : 'refine',
          ),
          expectedDocumentRevision: detail?.revision ?? revision!,
          idempotencyKey: draftKey(),
          jobId: null,
          phase: RegenerationAttemptPhase.starting,
        );
    setState(() {
      _wholeBusy = true;
      _wholeMessage = null;
    });
    try {
      if (saved == null) {
        final actual = await store.create(record);
        if (!current()) return;
        setState(() => _whole = actual);
        if (!identical(actual, record) ||
            actual.phase != RegenerationAttemptPhase.starting) {
          return;
        }
      } else {
        if (saved.phase == RegenerationAttemptPhase.starting) {
          await store.checkDocumentStart(saved, isCurrent: current);
        } else {
          await store.reconcilePending(saved, isCurrent: current);
        }
        if (!current()) return;
      }
      final DocumentAIResult result;
      try {
        if (kind == null) {
          result = await widget.api.documentChatRequest(
            device,
            profile,
            application,
            record.idempotencyKey,
            refineSet: refineSet,
            originals: originals,
            revision: saved == null ? revision : null,
            text: saved == null ? instruction : null,
          );
          if (saved?.jobId != null && saved!.jobId != result.jobId) {
            throw const FormatException('Document chat job changed.');
          }
        } else if (saved == null) {
          result = await widget.api.startDocumentAI(
            device,
            profile,
            application,
            kind,
            revision!,
            record.idempotencyKey,
            original: detail,
            instruction: instruction,
            targetUnitId: target?.id,
            writeEmail: writeEmail,
          );
        } else if (saved.phase == RegenerationAttemptPhase.starting) {
          result = await widget.api.documentAIReceipt(
            device,
            profile,
            application,
            kind,
            saved.idempotencyKey,
          );
        } else {
          result = await widget.api.documentAIStatus(
            device,
            profile,
            application,
            kind,
            saved.jobId!,
          );
        }
      } on LiveError catch (error) {
        if (saved != null ||
            kind != null && !device.browser && kind != DocumentKind.email) {
          rethrow;
        }
        await store.rejectDocumentStart(record, error);
        if (current()) {
          setState(() {
            _whole = null;
            _wholeMessage = error.message;
          });
        }
        return;
      }
      final next = RegenerationAttemptRecord(
        scope: record.scope,
        expectedDocumentRevision: record.expectedDocumentRevision,
        idempotencyKey: record.idempotencyKey,
        jobId: result.jobId,
        phase: switch (result.status) {
          'FAILED' => RegenerationAttemptPhase.failed,
          'UNKNOWN' => RegenerationAttemptPhase.ambiguous,
          _ => RegenerationAttemptPhase.pending,
        },
      );
      if (result.isConfirmedSuccess) {
        await store.clear(next, result);
      } else {
        await store.update(next);
      }
      if (!current()) return;
      setState(() => _whole = result.isConfirmedSuccess ? null : next);
      if (result.isConfirmedSuccess) {
        if (refineSet) {
          setState(
            () => _wholeMessage = 'Review the reply in Document conversation.',
          );
          _refreshAllDocuments();
        } else if (kind == null) {
          setState(
            () => _wholeMessage = 'Answer saved in Document conversation.',
          );
        } else {
          _refreshDocument(kind);
          _reopenAfterChange = kind;
          widget.onRestore?.call();
        }
      }
    } catch (_) {
      if (!current()) return;
      setState(() {
        if (_whole == null && saved == null) {
          _wholeMessage =
              'Could not save the request. Nothing was sent. Check local storage and reopen this application.';
          return;
        }
        _wholeMessage = saved != null
            ? 'Status unavailable. The request is still saved on this device.'
            : ask
            ? 'Could not confirm your question. Check the conversation or use Find request.'
            : 'Could not confirm the AI request. Review the saved document before making another change.';
      });
    } finally {
      if (current()) setState(() => _wholeBusy = false);
    }
  }

  Future<void> _posting() async {
    final revision = widget.postingRevision;
    if (revision == null || !_canStartAI || !widget.chat) return;
    final scope = widget;
    final generation = _scopeGeneration;
    bool current() =>
        _isRestoreCurrent(
          generation,
          scope.device,
          scope.profile,
          scope.applicationId,
        ) &&
        _canStartAI;
    final key = draftKey();
    var text = '';
    var busy = false;
    var retry = false;
    String? error;
    final sent = await showDialog<bool>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, update) {
          Future<void> submit() async {
            if (!current() || busy) return;
            if (text.isEmpty) {
              update(() => error = 'Write a message first.');
              return;
            }
            update(() => busy = true);
            try {
              await scope.api.postingReply(
                scope.device,
                scope.profile,
                scope.applicationId,
                key,
                revision,
                text,
              );
              if (ctx.mounted) Navigator.pop(ctx, true);
            } catch (e) {
              if (!ctx.mounted) return;
              final refused =
                  e is LiveError &&
                  const {
                    400,
                    401,
                    403,
                    404,
                    409,
                    413,
                    415,
                    422,
                  }.contains(e.status);
              update(() {
                busy = false;
                retry = !refused;
                error = refused
                    ? 'Reopen this application to check its latest messages.'
                    : 'Could not confirm your message. Retry the same message or check the conversation.';
              });
            }
          }

          return PopScope(
            canPop: !busy,
            child: AlertDialog(
              scrollable: true,
              title: const Text('Message about posting'),
              content: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  const Text(
                    'No document is selected. Save a message and get instructions for choosing what to change. No provider will be contacted.',
                  ),
                  TextField(
                    autofocus: true,
                    readOnly: busy || error != null && text.isNotEmpty,
                    maxLength: 2000,
                    maxLines: 4,
                    decoration: const InputDecoration(labelText: 'Message'),
                    onChanged: (v) {
                      text = v.trim();
                      error = null;
                    },
                  ),
                  if (error != null) Text(error!),
                ],
              ),
              actions: [
                TextButton(
                  onPressed: busy ? null : () => Navigator.pop(ctx, false),
                  child: const Text('Cancel'),
                ),
                TextButton(
                  onPressed:
                      busy ||
                          !current() ||
                          error != null && !retry && text.isNotEmpty
                      ? null
                      : submit,
                  child: Text(retry ? 'Retry message' : 'Save message'),
                ),
              ],
            ),
          );
        },
      ),
    );
    if (sent == true && current()) await _chat();
  }

  Future<void> _chat() async {
    final scope = widget;
    final generation = _scopeGeneration;
    bool current() =>
        mounted &&
        generation == _scopeGeneration &&
        widget.chat &&
        scope.isScopeCurrent?.call() != false;
    bool writable() =>
        current() &&
        widget.undoMessage &&
        _canChange &&
        _manual == null &&
        !_reading;
    if (!current() || _reading) return;
    var attempted = false;
    await Navigator.push<void>(
      context,
      MaterialPageRoute<void>(
        builder: (_) => DocumentChatScreen(
          current: current,
          writable: writable,
          load: (before) => scope.api.documentMessages(
            scope.device,
            scope.profile,
            scope.applicationId,
            before,
          ),
          undo: (key, message) {
            attempted = true;
            return scope.api.undoMessage(
              scope.device,
              scope.profile,
              scope.applicationId,
              key,
              message,
            );
          },
        ),
      ),
    );
    if (attempted && current()) _refreshAllDocuments();
  }

  Future<void> _history(List<DocumentSummary> documents) async {
    final generation = _scopeGeneration;
    final scope = widget;
    bool current() =>
        mounted &&
        generation == _scopeGeneration &&
        widget.restoreGroup &&
        _canChange &&
        _manual == null &&
        scope.isScopeCurrent?.call() != false;
    if (!current() || _reading) return;
    var attempted = false;
    await Navigator.push<void>(
      context,
      MaterialPageRoute<void>(
        builder: (_) => DocumentHistory(
          documents: documents,
          current: current,
          versions: (kind) => scope.api.versions(
            scope.device,
            scope.profile,
            scope.applicationId,
            kind,
          ),
          restore: (key, targets) {
            attempted = true;
            return scope.api.restoreDocuments(
              scope.device,
              scope.profile,
              scope.applicationId,
              key,
              {
                'expectedApplicationRevision': scope.writeRevision!,
                'documents': targets,
              },
            );
          },
        ),
      ),
    );
    if (!attempted || !current()) return;
    _refreshAllDocuments();
  }

  void _refreshAllDocuments() {
    _invalidatePreview();
    setState(() {
      _regenerationStates.removeWhere(
        (_, state) =>
            state.phase == _RegenerationPhase.succeeded ||
            state.phase == _RegenerationPhase.changed,
      );
      _expandedDocuments.clear();
      _expandedVersions.clear();
      _detailFutures.clear();
      _versionsFutures.clear();
      _versionFutures.clear();
      _documentsFuture = _loadDocuments();
    });
    widget.onRestore?.call();
  }

  Future<void> _draftSections() async {
    final generation = _scopeGeneration;
    final owner = widget.isScopeCurrent;
    final sent = widget.sentCopy;
    final sentLayout = sent && widget.changeSections;
    final writable = sent || widget.changeSections;
    final add = widget.addSection;
    final create = widget.createSection;
    final item = widget.addItem;
    final entries = widget.entries;
    bool current() =>
        mounted &&
        generation == _scopeGeneration &&
        (owner?.call() ?? true) &&
        widget.sentCopy == sent &&
        (sent
            ? widget.changeSections == sentLayout
            : widget.sections && widget.changeSections == writable) &&
        widget.addSection == add &&
        widget.createSection == create &&
        widget.addItem == item &&
        widget.entries == entries &&
        (!writable || _canStartAI);
    if (!current() || _reading) return;
    var attempted = false;
    await Navigator.push<void>(
      context,
      MaterialPageRoute<void>(
        builder: (_) => ResumeSectionsScreen(
          api: widget.api,
          device: widget.device,
          profile: widget.profile,
          application: widget.applicationId,
          name: widget.draftName,
          writable: writable,
          sent: sent,
          allowSentLayout: sentLayout,
          addSection: add,
          createSection: create,
          addItem: item,
          entries: entries,
          current: current,
          onWrite: () {
            attempted = true;
          },
        ),
      ),
    );
    if (attempted && current()) {
      if (sent || add || create || item || entries != noDraftEntries) {
        _refreshAllDocuments();
      } else {
        _refreshAppearance();
      }
    }
  }

  Future<void> _appearance() async {
    final generation = _scopeGeneration;
    final owner = widget.isScopeCurrent;
    final writable = widget.changeAppearance;
    bool current() =>
        mounted &&
        generation == _scopeGeneration &&
        (owner?.call() ?? true) &&
        widget.appearance &&
        widget.changeAppearance == writable &&
        (!writable || _canStartAI);
    if (!current() || _reading) return;
    final saved = await showDialog<bool>(
      context: context,
      barrierDismissible: false,
      builder: (_) => DraftAppearanceDialog(
        api: widget.api,
        device: widget.device,
        profile: widget.profile,
        application: widget.applicationId,
        writable: writable,
        current: current,
      ),
    );
    if (saved != true || !current()) return;
    _refreshAppearance();
  }

  void _refreshAppearance() {
    _invalidatePreview();
    setState(() {
      _documentsFuture = _loadDocuments();
      for (final kind in [DocumentKind.resume, DocumentKind.coverLetter]) {
        if (_detailFutures.containsKey(kind)) {
          _detailFutures[kind] = _loadDetail(kind);
        }
      }
    });
    widget.onRestore?.call();
  }

  Future<({bool forget, Map<String, String> style})?> _chooseStyle(
    PdfStyles catalog,
    Map<String, String>? saved,
    bool readFailed,
  ) {
    final selected = <String, String>{...?saved};
    Widget field(String key, String label, Map<String, String> options) =>
        DropdownButtonFormField<String>(
          decoration: InputDecoration(labelText: label),
          initialValue: selected[key] ?? '',
          isExpanded: true,
          items: [
            DropdownMenuItem(
              value: '',
              child: Text(key == 'themeId' ? 'Saved theme' : 'Theme default'),
            ),
            for (final entry in options.entries)
              DropdownMenuItem(
                value: entry.key,
                child: Text(entry.value, overflow: TextOverflow.ellipsis),
              ),
          ],
          onChanged: (value) {
            if (value == null || value.isEmpty) {
              selected.remove(key);
            } else {
              selected[key] = value;
            }
          },
        );
    return showDialog<({bool forget, Map<String, String> style})>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('PDF style'),
        scrollable: true,
        content: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              kIsWeb
                  ? 'Choose a theme and fonts for this download. Your saved document stays the same.'
                  : readFailed
                  ? 'Could not read this device’s style. You can still preview a new one.'
                  : saved != null && saved.isEmpty
                  ? 'A remembered option is unavailable. Choose a new style or forget the old one.'
                  : 'Preview and share without changing the saved document. You can remember these choices after previewing.',
            ),
            const SizedBox(height: 16),
            field('themeId', 'Theme', catalog.themes),
            const SizedBox(height: 12),
            field('headFont', 'Heading font', catalog.fonts),
            const SizedBox(height: 12),
            field('bodyFont', 'Body font', catalog.fonts),
          ],
        ),
        actions: [
          if (saved != null || readFailed)
            TextButton(
              onPressed: () =>
                  Navigator.pop(ctx, (forget: true, style: selected)),
              child: const Text('Forget style'),
            ),
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () =>
                Navigator.pop(ctx, (forget: false, style: selected)),
            child: const Text(kIsWeb ? 'Download styled PDF' : 'Preview style'),
          ),
        ],
      ),
    );
  }

  Future<void> _readApplication({
    DocumentDetail? document,
    bool preview = false,
    bool customize = false,
    bool calendar = false,
  }) async {
    if (_reading) return;
    final generation = _scopeGeneration;
    final device = widget.device;
    final application = widget.applicationId;
    final profile = widget.profile;
    final source = _detailFutures[document?.kind];
    final owner = widget.isScopeCurrent;
    bool current() =>
        _isRestoreCurrent(generation, device, profile, application) &&
        (document != null
            ? widget.pdf &&
                  (!customize || widget.styles) &&
                  (owner?.call() ?? true) &&
                  identical(source, _detailFutures[document.kind])
            : calendar
            ? widget.calendar
            : widget.gmail);
    if (!current()) return;
    setState(() => _reading = true);
    try {
      if (document != null) {
        Map<String, String> style = const {};
        Future<void> Function()? remember;
        if (customize) {
          final store = kIsWeb
              ? null
              : PdfStyleStore(device, profile, application, document);
          final catalog = await widget.api.pdfStyles(
            device,
            profile,
            application,
          );
          if (!mounted || !current()) return;
          Map<String, String>? saved;
          var readFailed = false;
          try {
            saved = await store?.read(catalog);
          } catch (_) {
            readFailed = true;
          }
          if (!mounted || !current()) return;
          setState(() => _reading = false);
          final choice = await _chooseStyle(catalog, saved, readFailed);
          if (choice == null || !mounted || !current()) return;
          setState(() => _reading = true);
          if (choice.forget) {
            try {
              await store?.forget();
            } catch (_) {
              if (mounted && current()) {
                ScaffoldMessenger.of(context).showSnackBar(
                  const SnackBar(
                    content: Text('Could not forget the style on this device.'),
                  ),
                );
              }
            }
            return;
          }
          style = choice.style;
          if (store != null && style.isNotEmpty) {
            remember = () => store.save(style, catalog);
          }
        }
        final file = await widget.api.documentPdf(
          device,
          profile,
          application,
          document,
          style: style,
        );
        if (!mounted || !current()) return;
        final title = _kindLabel(document.kind);
        final output = widget.pdfOutput;
        if (preview) {
          final invalidated = Completer<void>();
          _preview = invalidated;
          setState(() => _reading = false);
          final canvas = DossierScope.of(context).palette.canvas;
          try {
            await showDialog<void>(
              context: context,
              useSafeArea: false,
              builder: (_) => PdfProof(
                bytes: file.bytes,
                filename: file.filename,
                title: title,
                output: output,
                current: current,
                invalidated: invalidated.future,
                canvas: canvas,
                remember: remember,
              ),
            );
          } finally {
            if (identical(_preview, invalidated)) _invalidatePreview();
          }
        } else {
          await output.share(file.bytes, file.filename);
        }
      } else {
        final entries = await widget.api.linkedActivity(
          device,
          profile,
          application,
          calendar: calendar,
        );
        if (!mounted || !current()) return;
        await showDialog<void>(
          context: context,
          builder: (context) => AlertDialog(
            title: Text(
              calendar ? 'Calendar interview' : 'Linked Gmail messages',
            ),
            scrollable: true,
            content: Text(
              entries.isEmpty
                  ? (calendar ? 'No linked interview.' : 'No linked messages.')
                  : entries.join('\n\n'),
            ),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(context),
                child: const Text('Close'),
              ),
            ],
          ),
        );
      }
    } catch (_) {
      if (mounted && current()) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text(
              'Could not load this item. Refresh the application and try again.',
            ),
          ),
        );
      }
    } finally {
      if (mounted && generation == _scopeGeneration) {
        setState(() => _reading = false);
      }
    }
  }

  Widget _documentList(BuildContext context) {
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          'Saved text and version history',
          style: Theme.of(context).textTheme.bodySmall?.copyWith(
            color: DossierScope.of(context).palette.muted,
          ),
        ),
        const SizedBox(height: 12),
        if (_wholeMessage != null) Text(_wholeMessage!),
        if (_reading) const LinearProgressIndicator(),
        if (widget.chat &&
            (widget.askRevision != null || widget.postingRevision != null))
          Wrap(
            children: [
              if (widget.askRevision != null && widget.documentAILookup)
                TextButton(
                  onPressed: _canStartAI && !_reading
                      ? () => _documentAI(null)
                      : null,
                  child: const Text('Ask about this job'),
                ),
              if (widget.postingRevision != null)
                TextButton(
                  onPressed: _canStartAI && !_reading ? _posting : null,
                  child: const Text('Message about posting'),
                ),
            ],
          ),
        if (widget.chat)
          TextButton.icon(
            icon: const Icon(Icons.forum_outlined),
            onPressed: _reading || _manual != null ? null : _chat,
            label: const Text('Document conversation'),
          ),
        if (widget.gmail || widget.calendar)
          Wrap(
            children: [
              if (widget.gmail)
                TextButton(
                  onPressed: _reading ? null : () => _readApplication(),
                  child: const Text('Linked Gmail messages'),
                ),
              if (widget.calendar)
                TextButton(
                  onPressed: _reading
                      ? null
                      : () => _readApplication(calendar: true),
                  child: const Text('Calendar interview'),
                ),
            ],
          ),
        if (_wholeBusy)
          const Text('Checking AI request…')
        else if (_whole case final record?) ...[
          Text(switch (record.phase) {
            _ when record.scope.kind == RegenerationKind.message =>
              'Check your draft request in Saved message.',
            _ when record.scope.kind == RegenerationKind.requirements =>
              'Check your requirements request in Notes, interviews and history.',
            _ when record.scope.kind == RegenerationKind.interview =>
              'Check interview preparation in Notes, interviews and history.',
            _
                when record.scope.kind == RegenerationKind.question &&
                    !_canCheckDocument(record) =>
              'Question unresolved. Check the conversation before asking again.',
            RegenerationAttemptPhase.pending
                when record.scope.kind == RegenerationKind.question =>
              'Check whether your answer is ready.',
            RegenerationAttemptPhase.pending
                when record.scope.kind == RegenerationKind.documentSet &&
                    _canCheckDocument(record) =>
              'Check whether your drafts are ready.',
            RegenerationAttemptPhase.starting when _canCheckDocument(record) =>
              'Check whether Vitae received your request. This will not send it again.',
            RegenerationAttemptPhase.pending when !_canCheckDocument(record) =>
              'Status checks are disabled. Your document request is saved on this device.',
            RegenerationAttemptPhase.pending =>
              'Check whether the ${_kindLabel(_documentKind(record.scope.kind))} is ready.',
            RegenerationAttemptPhase.failed =>
              'AI generation stopped before writing. Review the application.',
            _ =>
              'AI outcome unknown. Review the saved document before making another change.',
          }),
          if (_canCheckDocument(record))
            TextButton(
              onPressed: () => _documentAI(
                record.scope.kind == RegenerationKind.question ||
                        record.scope.kind == RegenerationKind.documentSet
                    ? null
                    : _documentKind(record.scope.kind),
                saved: record,
              ),
              child: Text(
                record.phase == RegenerationAttemptPhase.starting
                    ? 'Find request'
                    : 'Check status',
              ),
            ),
        ],
        if (_regenerationStoreBlocked) ...[
          _regenerationStatus(
            const _RegenerationState(
              _RegenerationPhase.ambiguous,
              'Regeneration is unavailable until its saved attempt state can be read. Check the saved document in the web app.',
            ),
          ),
          const SizedBox(height: 12),
        ],
        FutureBuilder<List<DocumentSummary>>(
          future: _documentsFuture,
          builder: (context, snapshot) {
            if (snapshot.connectionState == ConnectionState.waiting) {
              return const _Loading(label: 'Loading documents…');
            }
            if (snapshot.hasError) {
              return _ErrorRetry(
                message:
                    'Could not load documents. Check your connection and retry.',
                onRetry: () => setState(() {
                  _documentsFuture = _loadDocuments();
                }),
              );
            }
            final documents = snapshot.data ?? const <DocumentSummary>[];
            if (documents.isEmpty && widget.generateRevision == null) {
              return const EmptyState(
                title: 'No tailored documents yet',
                message:
                    'Create or write documents in the web app, then refresh this view.',
                icon: Icons.description_outlined,
              );
            }
            return Column(
              children: [
                if (widget.appearance &&
                    documents.any((doc) => doc.kind != DocumentKind.email))
                  TextButton.icon(
                    onPressed:
                        _reading || widget.changeAppearance && !_canStartAI
                        ? null
                        : _appearance,
                    icon: const Icon(Icons.palette_outlined),
                    label: const Text('Draft appearance'),
                  ),
                if ((widget.sections || widget.sentCopy) &&
                    documents.any((doc) => doc.kind == DocumentKind.resume))
                  TextButton.icon(
                    onPressed:
                        _reading ||
                            (widget.sentCopy || widget.changeSections) &&
                                !_canStartAI
                        ? null
                        : _draftSections,
                    icon: const Icon(Icons.view_list_outlined),
                    label: Text(
                      widget.sentCopy ? 'Edit sent copy' : 'Draft sections',
                    ),
                  ),
                if (documents.length >= 2 &&
                    widget.chat &&
                    widget.refineSetRevision != null &&
                    widget.refineSetStatus &&
                    widget.documentAILookup)
                  TextButton.icon(
                    onPressed: _canStartAI && !_reading
                        ? () => _documentAI(null, originals: documents)
                        : null,
                    icon: const Icon(Icons.edit_note_outlined),
                    label: const Text('Refine drafts together'),
                  ),
                if (widget.restoreGroup &&
                    widget.writeRevision != null &&
                    documents.any((doc) => doc.versionCount > 0))
                  TextButton.icon(
                    onPressed: _reading || !_canChange || _manual != null
                        ? null
                        : () => _history(documents),
                    icon: const Icon(Icons.history),
                    label: const Text('Document history'),
                  ),
                for (final document in documents) _documentTile(document),
                if (_canWriteEmail &&
                    !documents.any((doc) => doc.kind == DocumentKind.email))
                  TextButton(
                    onPressed: _canStartAI
                        ? () =>
                              _documentAI(DocumentKind.email, writeEmail: true)
                        : null,
                    child: const Text('Write email'),
                  ),
                if (widget.generateRevision != null)
                  for (final kind in [
                    DocumentKind.resume,
                    DocumentKind.coverLetter,
                  ])
                    if (!documents.any((doc) => doc.kind == kind))
                      TextButton(
                        onPressed: _canStartAI ? () => _documentAI(kind) : null,
                        child: Text('Generate ${_kindLabel(kind)}'),
                      ),
              ],
            );
          },
        ),
      ],
    );
  }

  Widget _documentTile(DocumentSummary document) {
    final kind = document.kind;
    return Padding(
      padding: const EdgeInsets.only(bottom: 10),
      child: PaperCard(
        padding: EdgeInsets.zero,
        child: Material(
          color: Colors.transparent,
          child: ExpansionTile(
            key: ValueKey('$_scopeKey|${document.id}'),
            title: Text(_kindLabel(kind)),
            subtitle: Text(
              '${document.versionCount} versions · ${document.trimmedCount} left out',
            ),
            maintainState: true,
            initiallyExpanded: _expandedDocuments.contains(kind),
            onExpansionChanged: (expanded) {
              setState(() {
                if (expanded) {
                  _expandedDocuments.add(kind);
                  _ensureDetail(kind);
                } else {
                  _expandedDocuments.remove(kind);
                }
              });
            },
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(16, 0, 16, 16),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    FutureBuilder<DocumentDetail>(
                      future: _detailFutures[kind],
                      builder: (context, snapshot) =>
                          _detailContent(kind, snapshot),
                    ),
                    const SizedBox(height: 16),
                    FutureBuilder<List<VersionSummary>>(
                      future: _versionsFutures[kind],
                      builder: (context, snapshot) =>
                          _versionsContent(kind, snapshot),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _detailContent(
    DocumentKind kind,
    AsyncSnapshot<DocumentDetail> snapshot,
  ) {
    if (snapshot.connectionState == ConnectionState.waiting) {
      return const _Loading(label: 'Loading document…');
    }
    if (snapshot.hasError) {
      return _ErrorRetry(
        message:
            'Could not load this document. The other documents are still available.',
        onRetry: () => setState(() => _retryDetail(kind)),
      );
    }
    final detail = snapshot.data;
    if (detail == null) {
      return const EmptyState(
        title: 'Document unavailable',
        message: 'The server returned no document content.',
        icon: Icons.description_outlined,
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          'Saved ${formatLongDate(detail.updatedAt)} · revision ${detail.revision}',
          style: Theme.of(context).textTheme.bodySmall,
        ),
        const SizedBox(height: 10),
        if (widget.refineRevision != null &&
            (kind != DocumentKind.email || _canRefineEmail(detail)))
          TextButton(
            onPressed: _canStartAI
                ? () => _documentAI(kind, detail: detail)
                : null,
            child: const Text('Refine with AI'),
          ),
        if (_canUndoEmail(kind) && detail.undoEmailJobId != null)
          _changeControl(
            kind,
            part: _Part.undoEmail,
            job: detail.undoEmailJobId,
          ),
        if (kind == DocumentKind.email &&
            _canWriteEmail &&
            _completeEmail(detail))
          TextButton(
            onPressed: _canStartAI
                ? () => _documentAI(kind, detail: detail, writeEmail: true)
                : null,
            child: const Text('Rewrite email'),
          ),
        if (widget.pdf && kind != DocumentKind.email)
          Wrap(
            children: [
              if (!kIsWeb)
                TextButton.icon(
                  onPressed: _reading
                      ? null
                      : () => _readApplication(document: detail, preview: true),
                  icon: const Icon(Icons.preview_outlined),
                  label: const Text('Preview PDF'),
                ),
              if (widget.styles)
                TextButton.icon(
                  onPressed: _reading
                      ? null
                      : () => _readApplication(
                          document: detail,
                          preview: !kIsWeb,
                          customize: true,
                        ),
                  icon: const Icon(Icons.text_fields),
                  label: const Text('PDF style'),
                ),
              TextButton.icon(
                onPressed: _reading
                    ? null
                    : () => _readApplication(document: detail),
                icon: const Icon(Icons.picture_as_pdf_outlined),
                label: const Text(kIsWeb ? 'Download PDF' : 'Share PDF'),
              ),
            ],
          ),
        if (_canArrange(kind) &&
            detail.partMoves != null &&
            kind == DocumentKind.coverLetter &&
            detail.units != null &&
            !detail.units!.any((u) => u.id == 'greeting'))
          _changeControl(kind, part: _Part.add),
        _units(detail.units, detail: detail),
        if (_canArrange(kind) &&
            detail.partMoves != null &&
            kind == DocumentKind.coverLetter &&
            detail.frameDefaults.isNotEmpty)
          ExpansionTile(
            title: const Text('Letter defaults'),
            subtitle: const Text(
              'These parts appear in the PDF. Putting one back saves the text shown here.',
            ),
            children: [
              for (final unit in detail.frameDefaults)
                PaperCard(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        unit.label,
                        style: Theme.of(context).textTheme.titleSmall,
                      ),
                      SelectableText(unit.text),
                      _changeControl(
                        kind,
                        unit: unit,
                        part: _Part.leaveDefault,
                      ),
                    ],
                  ),
                ),
            ],
          ),
        if (detail.trimmed != null && detail.trimmed!.isNotEmpty) ...[
          const SizedBox(height: 12),
          Material(
            color: Colors.transparent,
            child: ExpansionTile(
              title: Text('Left out (${detail.trimmed!.length})'),
              children: [
                for (final (index, entry) in detail.trimmed!.indexed) ...[
                  _trimmedTile(entry),
                  if (_canArrange(kind) &&
                      detail.partMoves != null &&
                      detail.units != null)
                    _changeControl(
                      kind,
                      part: _Part.putBack,
                      cut: entry,
                      index: index,
                    ),
                ],
              ],
            ),
          ),
        ],
      ],
    );
  }

  Widget _versionsContent(
    DocumentKind kind,
    AsyncSnapshot<List<VersionSummary>> snapshot,
  ) {
    if (snapshot.connectionState == ConnectionState.waiting) {
      return const _Loading(label: 'Loading version history…');
    }
    if (snapshot.hasError) {
      return _ErrorRetry(
        message:
            'Could not load version history. The saved document is still available.',
        onRetry: () => setState(() => _retryDetail(kind)),
      );
    }
    final versions = snapshot.data ?? const <VersionSummary>[];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          'Version history',
          style: Theme.of(context).textTheme.headlineSmall,
        ),
        const SizedBox(height: 8),
        if (versions.isEmpty)
          const Text('No retained versions.')
        else
          for (final version in versions) _versionTile(kind, version),
      ],
    );
  }

  Widget _versionTile(DocumentKind kind, VersionSummary version) {
    return PaperCard(
      padding: EdgeInsets.zero,
      child: Material(
        color: Colors.transparent,
        child: ExpansionTile(
          key: ValueKey('$_scopeKey|${kind.wireName}|${version.id}'),
          title: Text(_causeLabel(version.cause)),
          subtitle: Text(
            version.detail.isEmpty
                ? _versionTime(version)
                : '${version.detail}\n${_versionTime(version)}',
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
          ),
          maintainState: true,
          initiallyExpanded:
              _expandedVersions[kind]?.contains(version.id) ?? false,
          onExpansionChanged: (expanded) {
            setState(() {
              final expandedForKind = _expandedVersions.putIfAbsent(
                kind,
                () => <String>{},
              );
              if (expanded) {
                expandedForKind.add(version.id);
                _ensureVersion(kind, version.id);
              } else {
                expandedForKind.remove(version.id);
              }
            });
          },
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 0, 16, 16),
              child: FutureBuilder<VersionDetail>(
                future: _versionFutures[_versionKey(kind, version.id)],
                builder: (context, snapshot) {
                  if (snapshot.connectionState == ConnectionState.waiting) {
                    return const _Loading(label: 'Loading version…');
                  }
                  if (snapshot.hasError) {
                    return _ErrorRetry(
                      message:
                          'Could not load this version. The document is still available.',
                      onRetry: () => setState(() {
                        _versionFutures[_versionKey(kind, version.id)] =
                            _loadVersion(kind, version.id);
                      }),
                    );
                  }
                  final detail = snapshot.data;
                  if (detail == null) {
                    return const Text('This version returned no content.');
                  }
                  return Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      _units(detail.units),
                      const SizedBox(height: 10),
                      if (widget.writeRevision != null &&
                          detail.units != null &&
                          detail.kind == kind &&
                          detail.id == version.id)
                        _changeControl(kind, version: detail)
                      else
                        Text(
                          'Read-only history. Restore remains in the web app.',
                          style: Theme.of(context).textTheme.bodySmall
                              ?.copyWith(
                                color: DossierScope.of(context).palette.muted,
                              ),
                        ),
                    ],
                  );
                },
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _units(List<DocumentUnit>? units, {DocumentDetail? detail}) {
    if (units == null) {
      return const EmptyState(
        title: 'Content unavailable',
        message:
            'This saved content could not be read. Other document metadata is still available.',
        icon: Icons.warning_amber_outlined,
      );
    }
    if (units.isEmpty) {
      return const Text('This document has no units.');
    }
    return Column(
      children: [
        for (final unit in units) ...[
          PaperCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(unit.label, style: Theme.of(context).textTheme.titleSmall),
                const SizedBox(height: 8),
                SelectableText(unit.text),
                if (unit.unverified != null && unit.unverified!.isNotEmpty) ...[
                  const SizedBox(height: 8),
                  Text(
                    'Check: ${unit.unverified!.join(', ')}',
                    style: Theme.of(context).textTheme.bodySmall?.copyWith(
                      color: DossierScope.of(context).palette.danger,
                    ),
                  ),
                ],
                if (detail != null) ...[
                  const SizedBox(height: 10),
                  if (widget.writeRevision != null)
                    Wrap(
                      children: [
                        _changeControl(detail.kind, unit: unit),
                        if (_canUndoRewrite(detail.kind) &&
                            detail.undoRewrites.containsKey(unit.id))
                          _changeControl(
                            detail.kind,
                            unit: unit,
                            part: _Part.undoRewrite,
                            job: detail.undoRewrites[unit.id],
                          ),
                        if (_canArrange(detail.kind) &&
                            detail.partMoves != null)
                          for (final action in _partActions(detail, unit))
                            _changeControl(
                              detail.kind,
                              unit: unit,
                              part: action,
                            ),
                      ],
                    ),
                  if (widget.refineUnit &&
                      widget.refineRevision != null &&
                      (detail.kind != DocumentKind.email ||
                          _canRefineEmail(detail)) &&
                      canRefineUnit(detail.kind, unit.id))
                    TextButton(
                      onPressed: _canStartAI
                          ? () => _documentAI(
                              detail.kind,
                              detail: detail,
                              target: unit,
                            )
                          : null,
                      child: const Text('Refine this part'),
                    ),
                  _regenerationControl(detail, unit),
                ],
              ],
            ),
          ),
          const SizedBox(height: 10),
        ],
      ],
    );
  }

  bool get _canWriteEmail =>
      widget.writeEmail &&
      widget.emailWritingStatus &&
      widget.documentAILookup &&
      widget.generateRevision != null;

  bool _canRefineEmail(DocumentDetail detail) =>
      widget.refineEmail &&
      widget.emailAIStatus &&
      widget.documentAILookup &&
      _completeEmail(detail);

  bool _completeEmail(DocumentDetail detail) =>
      detail.kind == DocumentKind.email &&
      detail.units?.length == 3 &&
      detail.units!.map((u) => u.id).toSet().containsAll({
        'to',
        'subject',
        'body',
      });

  bool _canUndoRewrite(DocumentKind kind) =>
      widget.undoRewrite &&
      widget.writeRevision != null &&
      kind != DocumentKind.email;

  bool _canUndoEmail(DocumentKind kind) =>
      kind == DocumentKind.email &&
      widget.undoEmailRewrite &&
      widget.writeRevision != null;

  bool _canArrange(DocumentKind kind) =>
      widget.parts &&
      widget.writeRevision != null &&
      kind != DocumentKind.email;

  Iterable<_Part> _partActions(DocumentDetail doc, DocumentUnit unit) sync* {
    yield _Part.leaveOut;
    if (doc.kind == DocumentKind.coverLetter &&
        (unit.id.startsWith('paragraph:') || unit.id == 'greeting')) {
      yield _Part.add;
    }
    final moves = doc.partMoves?[unit.id];
    if (moves?.contains('earlier') == true) yield _Part.earlier;
    if (moves?.contains('later') == true) yield _Part.later;
  }

  bool get _canChange =>
      mounted &&
      widget.enabled &&
      widget.writeRevision != null &&
      widget.isScopeCurrent?.call() != false &&
      _activeRegeneration == null &&
      !_hasAmbiguousRegeneration;

  Future<void> _saveChange(_ManualChange draft) async {
    if (!_canChange || !identical(_manual, draft) || draft.saving) return;
    setState(() => draft.saving = true);
    bool current() => _canChange && identical(_manual, draft);
    try {
      final document = await _detailFutures[draft.kind]!;
      if (!current()) return;
      final versions = await _versionsFutures[draft.kind]!;
      if (!current()) return;
      final unit = draft.unit;
      final version = draft.version;
      final cut = draft.cut;
      if (document.kind != draft.kind ||
          document.units == null ||
          (draft.part == _Part.undoEmail
              ? (!_canUndoEmail(draft.kind) ||
                    draft.job == null ||
                    document.undoEmailJobId != draft.job)
              : draft.part == _Part.undoRewrite
              ? (!_canUndoRewrite(draft.kind) ||
                    draft.job == null ||
                    document.undoRewrites[unit?.id] != draft.job)
              : draft.part != null &&
                    (!_canArrange(draft.kind) || document.partMoves == null)) ||
          (cut != null &&
              (document.trimmed == null ||
                  document.trimmed!.indexOf(cut) != draft.index)) ||
          document.versionCount != versions.length ||
          (unit != null &&
              !(draft.part == _Part.leaveDefault
                      ? document.frameDefaults
                      : document.units!)
                  .contains(unit)) ||
          (version != null &&
              (version.documentId != document.id ||
                  !versions.any((entry) => entry.id == version.id)))) {
        throw const LiveError('Reload the document before saving.', 409);
      }
      final scope = widget;
      final change = draft.command;
      draft.submit ??= () => scope.api.changeDocument(
        scope.device,
        scope.profile,
        scope.applicationId,
        document,
        applicationRevision: scope.writeRevision!,
        latestVersionId: versions.firstOrNull?.id,
        idempotencyKey: draft.key,
        change: change,
      );
      await draft.submit!();
      if (!current()) return;
      _manual = null;
      if (draft.part == _Part.undoEmail) _reopenAfterChange = draft.kind;
      if (draft.part == _Part.undoRewrite) {
        _regenerationStates.remove(_regenerationKey(draft.kind, unit!.id));
      }
      _refreshDocument(draft.kind);
      // Ordinary edits also invalidate a draft's first-send revision.
      widget.onRestore?.call();
    } catch (error) {
      if (!current()) return;
      final status = error is LiveError ? error.status : 0;
      setState(() {
        draft.saving = false;
        draft.rejected =
            draft.submit == null ||
            const {400, 401, 403, 404, 409, 413, 415, 422}.contains(status);
        draft.error = switch (status) {
          409
              when draft.part == _Part.undoRewrite ||
                  draft.part == _Part.undoEmail =>
            'This rewrite can no longer be undone. Reload to see the current text and version history.',
          409 when draft.part != null =>
            'This change is unavailable. Reload and check the part, its section and any edits in progress.',
          409 =>
            'The document changed or this version is already current. Copy any edits, then refresh the application.',
          413 =>
            'This change is too large. Copy your text and shorten it before saving.',
          _ when draft.submit == null =>
            'Could not load the document and history. Refresh before saving.',
          _ when draft.rejected && error is LiveError => error.message,
          _ =>
            'Save unconfirmed. Retry the same change or reload to check the saved text.',
        };
      });
    }
  }

  Widget _changeControl(
    DocumentKind kind, {
    DocumentUnit? unit,
    VersionDetail? version,
    _Part? part,
    String? job,
    TrimmedEntry? cut,
    int? index,
  }) {
    final draft = _manual;
    if (draft == null ||
        draft.kind != kind ||
        draft.unit != unit ||
        draft.part != part ||
        draft.job != job ||
        draft.cut != cut ||
        draft.version != version) {
      final target = switch (cut) {
        TrimmedUnit(:final unit) => unit.label,
        TrimmedBullets(:final label) => '$label bullets',
        null => unit?.label,
      };
      return TextButton.icon(
        onPressed: !_canChange || draft != null
            ? null
            : () {
                if (!_canChange || _manual != null) return;
                setState(
                  () => _manual = _ManualChange(
                    kind,
                    unit,
                    version,
                    part,
                    cut,
                    index,
                    job,
                  ),
                );
              },
        icon: Icon(
          part?.icon ?? (unit != null ? Icons.edit_outlined : Icons.restore),
          size: 18,
        ),
        label: Text(
          part?.label ?? (unit != null ? 'Edit' : 'Restore version'),
          semanticsLabel: part == null || target == null
              ? null
              : part == _Part.add
              ? 'Add paragraph after $target'
              : '${part.label} $target',
        ),
      );
    }
    final adding = part == _Part.add;
    final limit = adding ? 5000 : 10000;
    final invalid = adding
        ? draft.text.trim().isEmpty || draft.text.length > limit
        : part == null &&
              unit != null &&
              (draft.text == unit.text ||
                  draft.text.length > 10000 ||
                  (draft.text.trim().isEmpty &&
                      !(kind.wireName == 'EMAIL' && unit.id == 'to')));
    return Column(
      key: ValueKey(draft.key),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (adding || (part == null && unit != null))
          TextFormField(
            initialValue: draft.text,
            readOnly: draft.saving || draft.submit != null || draft.rejected,
            minLines: 2,
            maxLines: 8,
            decoration: InputDecoration(
              labelText: adding ? 'New paragraph' : unit!.label,
              errorText: draft.text.length > limit
                  ? (adding
                        ? 'Limit: 5,000 characters.'
                        : 'Limit: 10,000 characters.')
                  : null,
            ),
            onChanged: (value) {
              if (!draft.saving && draft.submit == null) {
                setState(() => draft.text = value);
              }
            },
          )
        else if (part != null)
          Text(part.prompt)
        else
          const Text(
            'Replace the current document with this version? This can also restore omitted parts, resume details and skill selections.',
          ),
        if (draft.error != null) Text(draft.error!),
        Wrap(
          children: [
            TextButton(
              onPressed: draft.saving
                  ? null
                  : () async {
                      if (!await _confirmDiscard(draft) ||
                          !mounted ||
                          !identical(_manual, draft)) {
                        return;
                      }
                      setState(() => _manual = null);
                      if (draft.error != null) {
                        _refreshDocument(kind);
                        widget.onRestore?.call();
                      }
                    },
              child: Text(draft.error == null ? 'Cancel' : 'Reload'),
            ),
            if (!draft.rejected)
              FilledButton(
                onPressed:
                    !_canChange || draft.saving || draft.rejected || invalid
                    ? null
                    : () => _saveChange(draft),
                child: Text(
                  draft.saving
                      ? 'Saving…'
                      : draft.error != null
                      ? 'Retry save'
                      : part != null
                      ? (adding ? 'Save paragraph' : 'Confirm change')
                      : unit != null
                      ? 'Save'
                      : 'Confirm restore',
                ),
              ),
          ],
        ),
      ],
    );
  }

  Widget _regenerationControl(DocumentDetail detail, DocumentUnit unit) {
    final kind = RegenerationKind.fromDocumentKind(detail.kind);
    final key = _regenerationKey(detail.kind, unit.id);
    final state = _regenerationStates[key];
    final pending = _savedPending[key];
    final eligible = kind?.allowsUnit(unit.id) ?? false;
    final startBlocked =
        _manual != null ||
        _activeRegeneration != null ||
        _hasAmbiguousRegeneration ||
        state?.phase == _RegenerationPhase.failed ||
        widget.isScopeCurrent?.call() == false;
    if (kind == null ||
        state == null && (!widget.regenerationEnabled || !eligible)) {
      return const SizedBox.shrink();
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (state != null) _regenerationStatus(state),
        if (pending != null &&
            eligible &&
            widget.regenerationStatusEnabled) ...[
          const SizedBox(height: 8),
          TextButton.icon(
            onPressed:
                _manual != null ||
                    _activeRegeneration != null ||
                    _regenerationStoreBlocked ||
                    widget.isScopeCurrent?.call() == false
                ? null
                : () => _checkSaved(pending),
            icon: const Icon(Icons.refresh, size: 18),
            label: const Text('Check status'),
          ),
        ] else if (widget.regenerationEnabled && eligible) ...[
          if (state != null) const SizedBox(height: 8),
          Align(
            alignment: Alignment.centerLeft,
            child: TextButton.icon(
              onPressed: startBlocked
                  ? null
                  : () => _startRegeneration(detail, unit),
              icon: const Icon(Icons.refresh, size: 18),
              label: const Text('Regenerate'),
            ),
          ),
        ],
      ],
    );
  }

  Widget _regenerationStatus(_RegenerationState state) {
    final palette = DossierScope.of(context).palette;
    final active = switch (state.phase) {
      _RegenerationPhase.checking ||
      _RegenerationPhase.starting ||
      _RegenerationPhase.queued ||
      _RegenerationPhase.running => true,
      _ => false,
    };
    final color = switch (state.phase) {
      _RegenerationPhase.succeeded ||
      _RegenerationPhase.changed => palette.success,
      _RegenerationPhase.failed => palette.danger,
      _RegenerationPhase.ambiguous => palette.warning,
      _ => palette.muted,
    };
    final surface = switch (state.phase) {
      _RegenerationPhase.failed => palette.dangerSurface,
      _RegenerationPhase.ambiguous => palette.warningSurface,
      _ => palette.card,
    };
    final icon = switch (state.phase) {
      _RegenerationPhase.succeeded ||
      _RegenerationPhase.changed => Icons.check_circle_outline,
      _RegenerationPhase.failed => Icons.error_outline,
      _RegenerationPhase.ambiguous => Icons.warning_amber_outlined,
      _ => Icons.refresh,
    };
    return Semantics(
      liveRegion: true,
      label: state.message,
      child: PaperCard(
        padding: const EdgeInsets.all(12),
        color: surface,
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (active)
              const SizedBox(
                width: 18,
                height: 18,
                child: CircularProgressIndicator(strokeWidth: 2),
              )
            else
              Icon(icon, size: 20, color: color),
            const SizedBox(width: 10),
            Expanded(
              child: Text(
                state.message,
                style: Theme.of(
                  context,
                ).textTheme.bodySmall?.copyWith(color: color),
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _trimmedTile(TrimmedEntry entry) {
    switch (entry) {
      case TrimmedUnit():
        return ListTile(
          title: Text(entry.unit.label),
          subtitle: SelectableText(entry.unit.text),
        );
      case TrimmedBullets():
        return ListTile(
          title: Text(entry.label),
          subtitle: SelectableText(entry.lines.join('\n')),
        );
    }
  }

  String _kindLabel(DocumentKind kind) => switch (kind) {
    DocumentKind.resume => 'Resume',
    DocumentKind.coverLetter => 'Cover letter',
    DocumentKind.email => 'Email',
  };

  String _causeLabel(VersionCause cause) {
    final words = cause.wireName.toLowerCase().replaceAll('_', ' ');
    return words[0].toUpperCase() + words.substring(1);
  }

  String _versionTime(VersionSummary version) =>
      '${formatLongDate(version.createdAt)} · ${formatClock(version.createdAt)}';
}

enum _RegenerationPhase {
  pending,
  checking,
  starting,
  queued,
  running,
  succeeded,
  changed,
  failed,
  ambiguous,
}

enum _Part {
  undoEmail(
    'Undo email rewrite',
    Icons.restore,
    'Restore the previous subject, message and verification notes? The recipient stays the same. Nothing will be sent.',
  ),
  undoRewrite(
    'Undo rewrite',
    Icons.restore,
    'Restore the previous text and verification notes for this part? Other parts will stay as they are.',
  ),
  leaveDefault(
    'Leave out',
    Icons.remove_circle_outline,
    'Leave this default out of the letter? Putting it back will use this exact text.',
  ),
  leaveOut(
    'Leave out',
    Icons.remove_circle_outline,
    'Leave this part out of the draft? You can put it back later.',
  ),
  putBack('Put back', Icons.restore, 'Put this content back in the draft?'),
  earlier(
    'Move up',
    Icons.arrow_upward,
    'Move this part up one place within its section?',
  ),
  later(
    'Move down',
    Icons.arrow_downward,
    'Move this part down one place within its section?',
  ),
  add('Add paragraph', Icons.add, '');

  const _Part(this.label, this.icon, this.prompt);
  final String label, prompt;
  final IconData icon;
}

class _ManualChange {
  _ManualChange(
    this.kind,
    this.unit,
    this.version,
    this.part,
    this.cut,
    this.index,
    this.job,
  ) {
    text = initialText;
  }
  final _Part? part;
  final String? job;
  final TrimmedEntry? cut;
  final int? index;
  String get initialText => part == null ? unit?.text ?? '' : '';
  Json get command => switch (part) {
    _Part.undoEmail => {'operation': 'undoEmailRewrite', 'jobId': job!},
    _Part.undoRewrite => {
      'operation': 'undoRewrite',
      'unitId': unit!.id,
      'jobId': job!,
    },
    _Part.leaveDefault => {
      'operation': 'leaveOut',
      'unitId': unit!.id,
      'expected': unit!.text,
    },
    _Part.leaveOut => {'operation': 'leaveOut', 'unitId': unit!.id},
    _Part.putBack => {
      'operation': 'putBack',
      'unitId': switch (cut!) {
        TrimmedUnit(:final unit) => unit.id,
        TrimmedBullets(:final unitId) => unitId,
      },
      'index': index,
    },
    _Part.earlier || _Part.later => {
      'operation': 'move',
      'unitId': unit!.id,
      'direction': part!.name,
    },
    _Part.add => {
      'operation': 'addParagraph',
      'unitId': unit?.id ?? 'greeting',
      'text': text,
    },
    null =>
      unit != null
          ? {
              'operation': 'edit',
              'unitId': unit!.id,
              'expected': unit!.text,
              'text': text,
            }
          : {'operation': 'restore', 'versionId': version!.id},
  };
  final DocumentKind kind;
  final DocumentUnit? unit;
  final VersionDetail? version;
  final key = draftKey();
  late String text;
  String? error;
  bool saving = false;
  bool rejected = false;
  Future<void> Function()? submit;
}

class _RegenerationState {
  const _RegenerationState(this.phase, this.message);

  final _RegenerationPhase phase;
  final String message;
}

class _RegenerationAttempt {
  _RegenerationAttempt({
    required this.generation,
    required this.api,
    required this.device,
    required this.profile,
    required this.applicationId,
    required this.documentKind,
    required this.kind,
    required this.unitId,
    required this.stateKey,
    required this.expectedDocumentRevision,
    required this.idempotencyKey,
    this.statusOnly = false,
  });

  final int generation;
  final LiveApi api;
  final Device device;
  final String profile;
  final String applicationId;
  final DocumentKind documentKind;
  final RegenerationKind kind;
  final String unitId;
  final String stateKey;
  final String expectedDocumentRevision;
  final String idempotencyKey;
  final bool statusOnly;
  String? jobId;
  Timer? timer;
  int pollCount = 0;
  bool active = true;
}

class _Loading extends StatelessWidget {
  const _Loading({required this.label});

  final String label;

  @override
  Widget build(BuildContext context) => Semantics(
    liveRegion: true,
    label: label,
    child: Padding(
      padding: const EdgeInsets.symmetric(vertical: 20),
      child: Row(
        children: [
          const SizedBox(
            width: 20,
            height: 20,
            child: CircularProgressIndicator(strokeWidth: 2),
          ),
          const SizedBox(width: 12),
          Expanded(child: Text(label)),
        ],
      ),
    ),
  );
}

class _ErrorRetry extends StatelessWidget {
  const _ErrorRetry({required this.message, required this.onRetry});

  final String message;
  final VoidCallback onRetry;

  @override
  Widget build(BuildContext context) => Semantics(
    liveRegion: true,
    child: PaperCard(
      color: DossierScope.of(context).palette.dangerSurface,
      child: Row(
        children: [
          Expanded(child: Text(message)),
          TextButton(onPressed: onRetry, child: const Text('Retry')),
        ],
      ),
    ),
  );
}
