import 'dart:async';
import 'dart:convert';
import 'dart:math';
import 'dart:typed_data';

import 'package:crypto/crypto.dart' show sha256;
import 'package:flutter/foundation.dart' show immutable, mapEquals;
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:http/http.dart' as http;

import '../design/tokens.dart';
import 'demo_data.dart';
import 'live_dashboard.dart';
import 'position.dart';

part 'experience.dart';
part 'profile_entries.dart';
part 'entry_order.dart';
part 'asked_skills.dart';
part 'profile_target.dart';
part 'resume_settings.dart';
part 'theme_library.dart';
part 'draft_appearance.dart';
part 'resume_sections.dart';
part 'profile_management.dart';
part 'profile_translation.dart';
part 'translation_bookmark.dart';
part 'workspace.dart';
part 'custom_sections.dart';

typedef Json = Map<String, dynamic>;
typedef PortalResult = ({String status, int found, bool more});
typedef PdfDownload = ({Uint8List bytes, String filename});
typedef BasePdf = PdfDownload;
typedef PdfArchive = ({Uint8List bytes, String filename, int count});
typedef ProfileSkill = ({String name, String group});
typedef SkillList = ({String revision, List<ProfileSkill> items});
typedef ProfileLanguage = ({String id, String name, String level});
typedef LanguageList = ({String revision, List<ProfileLanguage> items});
const languageLevels = {
  'NATIVE': 'Native',
  'C2': 'Fluent (C2)',
  'C1': 'Advanced (C1)',
  'B2': 'Upper intermediate (B2)',
  'B1': 'Intermediate (B1)',
  'A2': 'Elementary (A2)',
  'A1': 'Beginner (A1)',
};
typedef SkillOrder = ({SkillList list, String order});
typedef ResumePhoto = ({String revision, String src, bool onResumes});

class AgentCandidate {
  AgentCandidate.fromJson(Json row)
    : id = row['candidateId'] as String,
      revision = row['revision'] as String,
      title = row['title'] as String,
      company = row['company'] as String,
      excerpt = row['excerpt'] as String,
      score = row['score'] as int,
      pending = row['pending'] as bool {
    if (!RegExp(r'^[a-zA-Z0-9_-]{1,100}$').hasMatch(id) ||
        !_isRegenerationTimestamp(revision) ||
        score < 0 ||
        score > 100) {
      throw const FormatException('Invalid candidate.');
    }
  }
  final String id, revision, title, company, excerpt;
  final int score;
  final bool pending;
}

typedef CandidatePage = ({List<AgentCandidate> items, String? next});

class AgentDraft {
  AgentDraft.fromJson(Json row)
    : id = row['candidateId'] as String,
      applicationId = row['applicationId'] as String,
      revision = row['revision'] as String,
      applicationRevision = row['applicationRevision'] as String,
      title = row['title'] as String,
      company = row['company'] as String,
      place = row['place'] as String,
      source = row['source'] as String,
      excerpt = row['excerpt'] as String,
      documents = row['documents'] as int {
    final valid = RegExp(r'^[a-zA-Z0-9_-]{1,100}$');
    if (!valid.hasMatch(id) ||
        !valid.hasMatch(applicationId) ||
        !_isRegenerationTimestamp(revision) ||
        !_isRegenerationTimestamp(applicationRevision) ||
        documents < 0) {
      throw const FormatException('Invalid agent draft.');
    }
  }
  final String id,
      applicationId,
      revision,
      applicationRevision,
      title,
      company,
      place,
      source,
      excerpt;
  final int documents;
}

typedef AgentPage = ({List<AgentDraft> items, String? next});

typedef ActivityEntry = ({
  ({String place, String people, int? minutes})? details,
  String title,
  String text,
  String? id,
  String? revision,
  String kind,
  String? created,
  List<ActivityPrep> prep,
});
typedef ActivityPrep = ({String text, String why, bool done, String? doneAt});
typedef ActivityData = ({
  String? requirementsCheck,
  String? historyAfter,
  String revision,
  List<ActivityEntry> entries,
  ActivityEntry? nextRound,
  LiveOffer? offer,
  List<SavedRequirement> match,
  Map<String, String> skillRoles,
});

class SavedRequirement {
  SavedRequirement.fromJson(Json row)
    : requirement = row['requirement'] as String,
      result = row['result'] as String,
      note = row['note'] as String?,
      addable = row['addable'] as String?,
      mustHave = row['mustHave'] as bool?,
      knownGapId = row['knownGapId'] as String? {
    if (requirement.trim().isEmpty ||
        requirement.length > 2000 ||
        !const ['covered', 'partial', 'gap'].contains(result) ||
        (knownGapId != null && (result != 'gap' || knownGapId!.isEmpty))) {
      throw const FormatException('Invalid saved requirement.');
    }
  }
  final String requirement, result;
  final String? note, knownGapId;
  final String? addable;
  final bool? mustHave;
}

class LiveOffer {
  LiveOffer.fromJson(Json row)
    : postedSalary = row['postedSalary'] as String,
      id = row['id'] as String?,
      revision = row['revision'] as String? {
    final raw = row['terms'] as Json?;
    if ((raw == null) != (id == null) ||
        (id == null) != (revision == null) ||
        (revision != null && !_isRegenerationTimestamp(revision!))) {
      throw const FormatException('Incomplete offer.');
    }
    terms = Map.unmodifiable({
      for (final name in [
        'salary',
        'holidays',
        'office',
        'startDate',
        'decideBy',
      ])
        name: raw == null ? '' : raw[name] as String,
    });
    for (final name in ['startDate', 'decideBy']) {
      final value = terms[name]!;
      if (value.isNotEmpty &&
          (value.length != 10 ||
              DateTime.tryParse(
                    '${value}T00:00:00Z',
                  )?.toIso8601String().substring(0, 10) !=
                  value)) {
        throw const FormatException('Invalid offer date.');
      }
    }
  }
  final String postedSalary;
  final String? id, revision;
  late final Map<String, String> terms;
}

List<T>? _decodeList<T>(dynamic value, T Function(dynamic) decode) {
  if (value == null) return null;
  return List<T>.unmodifiable((value as List<dynamic>).map(decode));
}

List<T> _decodeRequiredList<T>(dynamic value, T Function(dynamic) decode) =>
    _decodeList(value, decode)!;

final _regenerationTimestampPattern = RegExp(
  r'^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$',
);

bool _isRegenerationTimestamp(String value) {
  if (!_regenerationTimestampPattern.hasMatch(value)) return false;
  try {
    DateTime.parse(value);
    return true;
  } on FormatException {
    return false;
  }
}

dynamic _requiredProjectionField(Json data, String field) {
  if (!data.containsKey(field)) {
    throw FormatException('Missing regeneration field: $field');
  }
  return data[field];
}

String _requiredProjectionString(Json data, String field) {
  final value = _requiredProjectionField(data, field);
  if (value is! String || value.isEmpty) {
    throw FormatException('Invalid regeneration field: $field');
  }
  return value;
}

String? _nullableProjectionString(Json data, String field) {
  final value = _requiredProjectionField(data, field);
  if (value == null) return null;
  if (value is! String || value.isEmpty) {
    throw FormatException('Invalid regeneration field: $field');
  }
  return value;
}

bool _requiredProjectionBool(Json data, String field) {
  final value = _requiredProjectionField(data, field);
  if (value is! bool) {
    throw FormatException('Invalid regeneration field: $field');
  }
  return value;
}

String _projectionTimestamp(Json data, String field) {
  final value = _requiredProjectionString(data, field);
  if (!_isRegenerationTimestamp(value)) {
    throw FormatException('Invalid regeneration timestamp: $field');
  }
  return value;
}

void _expectProjectionFields(Json data, Set<String> expected) {
  if (data.length != expected.length ||
      data.keys.any((field) => !expected.contains(field))) {
    throw const FormatException('Unknown regeneration projection fields.');
  }
}

enum DocumentKind {
  resume('RESUME'),
  coverLetter('COVER_LETTER'),
  email('EMAIL');

  const DocumentKind(this.wireName);

  final String wireName;

  static DocumentKind fromWireName(String value) {
    for (final kind in values) {
      if (kind.wireName == value) return kind;
    }
    throw FormatException('Unknown document kind: $value');
  }
}

@immutable
class DocumentMessage {
  DocumentMessage.fromJson(Json data)
    : id = data['id'] as String,
      role = data['role'] as String,
      text = data['text'] as String,
      target = data['target'] as String?,
      createdAt = DateTime.parse(data['createdAt'] as String).toLocal(),
      undone = data['undone'] as bool,
      revision = data['undoRevision'] as String?,
      tone = data['tone'] as String?,
      previousTone = data['previousTone'] as String?,
      documents = List.unmodifiable([
        for (final name in (data['documents'] as List? ?? const []))
          DocumentKind.fromWireName(name as String),
      ]) {
    if (id.isEmpty ||
        !const {'USER', 'AI'}.contains(role) ||
        revision != null &&
            (role != 'AI' ||
                undone ||
                documents.isEmpty ||
                documents.toSet().length != documents.length ||
                !RegExp(r'^[0-9a-f]{64}$').hasMatch(revision!)) ||
        (tone == null) != (previousTone == null)) {
      throw const FormatException('Invalid document message.');
    }
  }
  final String id, role, text;
  final DateTime createdAt;
  final bool undone;
  final String? target, revision, tone, previousTone;
  final List<DocumentKind> documents;
}

typedef DocumentChatPage = ({List<DocumentMessage> items, String? before});

enum RegenerationKind {
  resume('RESUME'),
  coverLetter('COVER_LETTER'),
  email('EMAIL'),
  documentSet('DOCUMENT_SET'),
  interview('INTERVIEW_PREP'),
  requirements('REQUIREMENTS'),
  message('MESSAGE_DRAFT'),
  question('QUESTION');

  const RegenerationKind(this.wireName);

  final String wireName;

  static RegenerationKind? fromDocumentKind(DocumentKind kind) =>
      switch (kind) {
        DocumentKind.resume => RegenerationKind.resume,
        DocumentKind.coverLetter => RegenerationKind.coverLetter,
        DocumentKind.email => null,
      };

  static RegenerationKind fromWireName(String value) {
    for (final kind in values) {
      if (kind.wireName == value) return kind;
    }
    throw const FormatException('Unknown regeneration document kind.');
  }

  bool allowsUnit(String unitId) {
    if (unitId.isEmpty || unitId.length > 200) return false;
    return switch (this) {
      RegenerationKind.question ||
      RegenerationKind.interview ||
      RegenerationKind.requirements ||
      RegenerationKind.message ||
      RegenerationKind.documentSet ||
      RegenerationKind.email => false,
      RegenerationKind.resume => !const [
        'publication:',
        'certification:',
        'custom-entry:',
        'custom-line:',
        'custom-inline:',
      ].any(unitId.startsWith),
      RegenerationKind.coverLetter => !const {
        'sender',
        'date',
        'signature',
      }.contains(unitId),
    };
  }
}

bool canRefineUnit(DocumentKind kind, String id) => kind == DocumentKind.email
    ? id == 'subject' || id == 'body'
    : RegenerationKind.fromDocumentKind(kind)?.allowsUnit(id) == true &&
          !id.startsWith('custom-') &&
          !id.startsWith('publication:') &&
          !id.startsWith('certification:') &&
          !const {'date', 'sender', 'signature'}.contains(id) &&
          !id.contains('\u0000');

enum VersionCause {
  written('WRITTEN'),
  trimmed('TRIMMED'),
  regenerated('REGENERATED'),
  refined('REFINED'),
  undone('UNDONE'),
  beforeRestore('BEFORE_RESTORE'),
  restored('RESTORED'),
  byHand('BY_HAND');

  const VersionCause(this.wireName);

  final String wireName;

  static VersionCause fromWireName(String value) {
    for (final cause in values) {
      if (cause.wireName == value) return cause;
    }
    throw FormatException('Unknown version cause: $value');
  }
}

@immutable
class UnitServes {
  const UnitServes({required this.line, required this.requirements});

  factory UnitServes.fromJson(Json data) => UnitServes(
    line: data['line'] as String,
    requirements: _decodeRequiredList<String>(
      data['requirements'],
      (value) => value as String,
    ),
  );

  final String line;
  final List<String> requirements;
}

@immutable
class DocumentUnit {
  const DocumentUnit({
    required this.id,
    required this.label,
    required this.text,
    this.unverified,
    this.serves,
  });

  factory DocumentUnit.fromJson(Json data) => DocumentUnit(
    id: data['id'] as String,
    label: data['label'] as String,
    text: data['text'] as String,
    unverified: _decodeList<String>(
      data['unverified'],
      (value) => value as String,
    ),
    serves: _decodeList<UnitServes>(
      data['serves'],
      (value) => UnitServes.fromJson(value as Json),
    ),
  );

  final String id;
  final String label;
  final String text;
  final List<String>? unverified;
  final List<UnitServes>? serves;
}

@immutable
sealed class TrimmedEntry {
  const TrimmedEntry();

  factory TrimmedEntry.fromJson(Json data) {
    final kind = data['kind'];
    switch (kind) {
      case 'unit':
        return TrimmedUnit.fromJson(data);
      case 'bullets':
        return TrimmedBullets.fromJson(data);
      default:
        throw FormatException('Unknown trimmed entry kind: $kind');
    }
  }

  String get kind;
}

@immutable
class TrimmedUnit extends TrimmedEntry {
  const TrimmedUnit({
    required this.unit,
    required this.index,
    this.byHand,
    this.lessRelevant,
  });

  factory TrimmedUnit.fromJson(Json data) => TrimmedUnit(
    unit: DocumentUnit.fromJson(data['unit'] as Json),
    index: data['index'] as int,
    byHand: data['byHand'] as bool?,
    lessRelevant: data['lessRelevant'] as bool?,
  );

  final DocumentUnit unit;
  final int index;
  final bool? byHand;
  final bool? lessRelevant;

  @override
  String get kind => 'unit';
}

@immutable
class TrimmedBullets extends TrimmedEntry {
  const TrimmedBullets({
    required this.unitId,
    required this.label,
    required this.lines,
  });

  factory TrimmedBullets.fromJson(Json data) => TrimmedBullets(
    unitId: data['unitId'] as String,
    label: data['label'] as String,
    lines: _decodeRequiredList<String>(
      data['lines'],
      (value) => value as String,
    ),
  );

  final String unitId;
  final String label;
  final List<String> lines;

  @override
  String get kind => 'bullets';
}

@immutable
class DocumentSummary {
  const DocumentSummary({
    required this.id,
    required this.kind,
    required this.themeId,
    required this.writtenWith,
    required this.updatedAt,
    required this.revision,
    required this.versionCount,
    required this.trimmedCount,
  });

  factory DocumentSummary.fromJson(Json data) => DocumentSummary(
    id: data['id'] as String,
    kind: DocumentKind.fromWireName(data['kind'] as String),
    themeId: data['themeId'] as String?,
    writtenWith: data['writtenWith'] as String?,
    updatedAt: DateTime.parse(data['updatedAt'] as String).toLocal(),
    revision: data['revision'] as String,
    versionCount: data['versionCount'] as int,
    trimmedCount: data['trimmedCount'] as int,
  );

  final String id;
  final DocumentKind kind;
  final String? themeId;
  final String? writtenWith;
  final DateTime updatedAt;
  final String revision;
  final int versionCount;
  final int trimmedCount;
}

@immutable
class DocumentDetail extends DocumentSummary {
  const DocumentDetail({
    required super.id,
    required super.kind,
    required super.themeId,
    required super.writtenWith,
    required super.updatedAt,
    required super.revision,
    required super.versionCount,
    required super.trimmedCount,
    required this.units,
    required this.trimmed,
    this.frameDefaults = const [],
    this.partMoves,
    this.undoRewrites = const {},
    this.undoEmailJobId,
  });

  factory DocumentDetail.fromJson(Json data) {
    final summary = DocumentSummary.fromJson(data);
    final parts = data['parts'] as Json?;
    return DocumentDetail(
      id: summary.id,
      kind: summary.kind,
      themeId: summary.themeId,
      writtenWith: summary.writtenWith,
      updatedAt: summary.updatedAt,
      revision: summary.revision,
      versionCount: summary.versionCount,
      trimmedCount: summary.trimmedCount,
      units: _decodeList<DocumentUnit>(
        data['units'],
        (value) => DocumentUnit.fromJson(value as Json),
      ),
      trimmed: _decodeList<TrimmedEntry>(
        data['trimmed'],
        (value) => TrimmedEntry.fromJson(value as Json),
      ),
      frameDefaults:
          _decodeList<DocumentUnit>(
            parts?['defaults'],
            (value) => DocumentUnit.fromJson(value as Json),
          ) ??
          const [],
      partMoves: (parts?['moves'] as Json?)?.map(
        (id, moves) => MapEntry(id, List<String>.from(moves as List)),
      ),
      undoRewrites: Map<String, String>.from(
        data['undoRewrites'] as Json? ?? const {},
      ),
      undoEmailJobId: data['undoEmailJobId'] as String?,
    );
  }

  final List<DocumentUnit>? units;
  final List<TrimmedEntry>? trimmed;
  final List<DocumentUnit> frameDefaults;
  final Map<String, List<String>>? partMoves;
  final Map<String, String> undoRewrites;
  final String? undoEmailJobId;
}

@immutable
class VersionSummary {
  const VersionSummary({
    required this.id,
    required this.cause,
    required this.detail,
    required this.writtenWith,
    required this.createdAt,
  });

  factory VersionSummary.fromJson(Json data) => VersionSummary(
    id: data['id'] as String,
    cause: VersionCause.fromWireName(data['cause'] as String),
    detail: data['detail'] as String,
    writtenWith: data['writtenWith'] as String?,
    createdAt: DateTime.parse(data['createdAt'] as String).toLocal(),
  );

  final String id;
  final VersionCause cause;
  final String detail;
  final String? writtenWith;
  final DateTime createdAt;
}

@immutable
class VersionDetail extends VersionSummary {
  const VersionDetail({
    required super.id,
    required super.cause,
    required super.detail,
    required super.writtenWith,
    required super.createdAt,
    required this.documentId,
    required this.kind,
    required this.units,
  });

  factory VersionDetail.fromJson(Json data) {
    final summary = VersionSummary.fromJson(data);
    return VersionDetail(
      id: summary.id,
      cause: summary.cause,
      detail: summary.detail,
      writtenWith: summary.writtenWith,
      createdAt: summary.createdAt,
      documentId: data['documentId'] as String,
      kind: DocumentKind.fromWireName(data['kind'] as String),
      units: _decodeList<DocumentUnit>(
        data['units'],
        (value) => DocumentUnit.fromJson(value as Json),
      ),
    );
  }

  final String documentId;
  final DocumentKind kind;
  final List<DocumentUnit>? units;
}

enum RegenerationJobStatus {
  queued('QUEUED'),
  running('RUNNING'),
  done('DONE'),
  failed('FAILED');

  const RegenerationJobStatus(this.wireName);

  final String wireName;

  static RegenerationJobStatus fromWireName(String value) {
    for (final status in values) {
      if (status.wireName == value) return status;
    }
    throw const FormatException('Unknown regeneration job status.');
  }
}

enum RegenerationOutcome {
  rewritten('rewritten'),
  changed('changed');

  const RegenerationOutcome(this.wireName);

  final String wireName;

  static RegenerationOutcome fromWireName(String value) {
    for (final outcome in values) {
      if (outcome.wireName == value) return outcome;
    }
    throw const FormatException('Unknown regeneration outcome.');
  }
}

@immutable
class RegenerationVersion {
  const RegenerationVersion({required this.id, required this.createdAt});

  factory RegenerationVersion.fromJson(Json data) {
    _expectProjectionFields(data, const {'id', 'createdAt'});
    final id = _requiredProjectionString(data, 'id');
    if (id.length > 100 || id.contains('/')) {
      throw const FormatException('Invalid regeneration version id.');
    }
    return RegenerationVersion(
      id: id,
      createdAt: DateTime.parse(
        _projectionTimestamp(data, 'createdAt'),
      ).toLocal(),
    );
  }

  final String id;
  final DateTime createdAt;
}

@immutable
abstract interface class AttemptResult {
  String get jobId;
  bool get isConfirmedSuccess;
}

class DocumentAIResult implements AttemptResult {
  DocumentAIResult(Json data)
    : jobId = _requiredProjectionString(data, 'jobId'),
      status = _requiredProjectionString(data, 'status') {
    _expectProjectionFields(data, const {'jobId', 'status'});
    if (!RegExp(r'^[A-Za-z0-9_-]{1,100}$').hasMatch(jobId) ||
        !const {
          'QUEUED',
          'RUNNING',
          'DONE',
          'FAILED',
          'UNKNOWN',
        }.contains(status)) {
      throw const FormatException('Invalid document AI response.');
    }
  }
  @override
  final String jobId;
  final String status;
  @override
  bool get isConfirmedSuccess => status == 'DONE';
}

class RegenerationProjection implements AttemptResult {
  const RegenerationProjection({
    required this.jobId,
    required this.status,
    required this.step,
    required this.error,
    required this.jobRevision,
    required this.retryable,
    required this.outcomeUnknown,
    required this.documentRevision,
    required this.currentLatestVersion,
    required this.outcome,
  });

  factory RegenerationProjection.fromJson(Json data) {
    _expectProjectionFields(data, const {
      'jobId',
      'status',
      'step',
      'error',
      'jobRevision',
      'retryable',
      'outcomeUnknown',
      'documentRevision',
      'currentLatestVersion',
      'outcome',
    });
    final jobId = _requiredProjectionString(data, 'jobId');
    if (jobId.length > 100 || jobId.contains('/')) {
      throw const FormatException('Invalid regeneration job id.');
    }
    final status = RegenerationJobStatus.fromWireName(
      _requiredProjectionString(data, 'status'),
    );
    final outcomeValue = _nullableProjectionString(data, 'outcome');
    final outcome = outcomeValue == null
        ? null
        : RegenerationOutcome.fromWireName(outcomeValue);
    if ((status == RegenerationJobStatus.done) != (outcome != null)) {
      throw const FormatException('Regeneration status and outcome disagree.');
    }
    final latest = _requiredProjectionField(data, 'currentLatestVersion');
    if (latest != null && latest is! Json) {
      throw const FormatException('Invalid latest regeneration version.');
    }
    return RegenerationProjection(
      jobId: jobId,
      status: status,
      step: _nullableProjectionString(data, 'step'),
      error: _nullableProjectionString(data, 'error'),
      jobRevision: _projectionTimestamp(data, 'jobRevision'),
      retryable: _requiredProjectionBool(data, 'retryable'),
      outcomeUnknown: _requiredProjectionBool(data, 'outcomeUnknown'),
      documentRevision: _projectionTimestamp(data, 'documentRevision'),
      currentLatestVersion: latest == null
          ? null
          : RegenerationVersion.fromJson(latest as Json),
      outcome: outcome,
    );
  }

  @override
  final String jobId;
  final RegenerationJobStatus status;
  final String? step;
  final String? error;
  final String jobRevision;
  final bool retryable;
  final bool outcomeUnknown;
  final String documentRevision;
  final RegenerationVersion? currentLatestVersion;
  final RegenerationOutcome? outcome;

  @override
  bool get isConfirmedSuccess =>
      !outcomeUnknown &&
      status == RegenerationJobStatus.done &&
      outcome != null;
}

class InterviewReview {
  InterviewReview(Json data)
    : account = data['account'] as String,
      calendar = data['calendar'] as String,
      summary = data['summary'] as String,
      minutes = data['minutes'] as int,
      confirmation = data['confirmation'] as String {
    _expectProjectionFields(data, const {
      'account',
      'calendar',
      'summary',
      'minutes',
      'confirmation',
    });
    if (account.isEmpty ||
        calendar.isEmpty ||
        summary.isEmpty ||
        minutes < 1 ||
        minutes > 1440 ||
        !RegExp(r'^\d{13}\.[a-f0-9]{64}$').hasMatch(confirmation)) {
      throw const FormatException('Invalid interview review.');
    }
  }
  final String account, calendar, summary, confirmation;
  final int minutes;
}

class DeliveryReview {
  DeliveryReview(Json data)
    : account = data['account'] as String,
      to = data['to'] as String,
      subject = data['subject'] as String,
      body = data['body'] as String,
      attachments = List<String>.from(data['attachments'] as List),
      confirmation = data['confirmation'] as String,
      receipt = data['receipt'] as String {
    _expectProjectionFields(data, const {
      'account',
      'to',
      'subject',
      'body',
      'attachments',
      'confirmation',
      'receipt',
    });
    if ([
          account,
          to,
          subject,
          ...attachments,
        ].any((s) => s.trim().isEmpty || s.contains(RegExp(r'[\r\n\x00]'))) ||
        attachments.length > 2 ||
        body.trim().isEmpty ||
        body.length > 20000 ||
        !RegExp(r'^\d{13}\.[a-f0-9]{64}$').hasMatch(confirmation) ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(receipt)) {
      throw const FormatException('Invalid delivery review.');
    }
  }
  final String account, to, subject, body, confirmation, receipt;
  final List<String> attachments;
}

class ReplyReview {
  ReplyReview(Json data, ReplyDraft draft)
    : account = data['account'] as String,
      to = data['to'] as String,
      subject = data['subject'] as String,
      body = data['body'] as String,
      confirmation = data['confirmation'] as String,
      receipt = data['receipt'] as String {
    _expectProjectionFields(data, const {
      'account',
      'to',
      'subject',
      'body',
      'confirmation',
      'receipt',
    });
    if (account.isEmpty ||
        to.isEmpty ||
        to != draft.from ||
        subject.isEmpty ||
        body != draft.body ||
        body.trim().isEmpty ||
        !RegExp(r'^\d{13}\.[a-f0-9]{64}$').hasMatch(confirmation) ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(receipt)) {
      throw const FormatException('Invalid reply review.');
    }
  }
  final String account, to, subject, body, confirmation, receipt;
}

class ReplyDraft {
  ReplyDraft(Json data)
    : emailId = data['emailId'] as String,
      from = data['from'] as String,
      subject = data['subject'] as String,
      body = data['body'] as String,
      revision = data['revision'] as String {
    _expectProjectionFields(data, const {
      'emailId',
      'from',
      'subject',
      'body',
      'revision',
    });
    if (!RegExp(r'^[A-Za-z0-9_-]{1,100}$').hasMatch(emailId) ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        body.length > 20000) {
      throw const FormatException('Invalid reply draft.');
    }
  }
  final String emailId, from, subject, body, revision;
}

class LiveError implements Exception {
  const LiveError(this.message, [this.status = 0]);
  final String message;
  final int status;
}

Uri serverOrigin(String input) {
  final uri = Uri.tryParse(input.trim());
  if (uri == null ||
      uri.scheme != 'https' ||
      uri.host.isEmpty ||
      uri.userInfo.isNotEmpty ||
      uri.hasQuery ||
      uri.hasFragment ||
      (uri.path.isNotEmpty && uri.path != '/')) {
    throw const LiveError(
      'Enter the HTTPS address of your Vitae server, without a path.',
    );
  }
  return Uri.parse(uri.origin);
}

class Device {
  Device(this.origin, this.token, {String? deviceId})
    : deviceId = deviceId ?? draftKey(),
      browser = false;
  Device._browser(this.origin, this.deviceId) : token = '', browser = true;
  final bool browser;
  Map<String, String> get _credentials => browser
      ? {'X-Vitae-Web-Session': deviceId}
      : {'Authorization': 'Bearer $token'};
  final Uri origin;
  final String token;

  /// A random, non-secret identifier persisted beside the existing credential.
  /// Regeneration attempt records use this instead of storing the bearer token.
  final String deviceId;
  static const _key = 'dossier.device.v1';
  static const _storage = FlutterSecureStorage();

  static Future<Device?> load() async {
    final raw = await _storage.read(key: _key);
    if (raw == null) return null;
    final data = jsonDecode(raw) as Json;
    final savedId = data['deviceId'];
    if (savedId != null && (savedId is! String || savedId.isEmpty)) {
      throw const FormatException('Invalid saved device identifier.');
    }
    final device = Device(
      serverOrigin(data['origin']),
      data['token'],
      deviceId: savedId,
    );
    // Migrate legacy pairings so restoration keeps the exact device scope.
    if (savedId == null) await device.save();
    return device;
  }

  Future<void> save() async {
    if (browser) {
      throw StateError('Browser sessions are managed by the server.');
    }
    await _storage.write(
      key: _key,
      value: jsonEncode({
        'deviceId': deviceId,
        'origin': origin.origin,
        'token': token,
      }),
    );
  }

  static Future<void> forget() async {
    await _storage.delete(key: _key);
    await _storage.delete(key: ProfileSelection._selection);
  }
}

class Pairing {
  Pairing(Json data)
    : id = data['id'],
      code = data['code'],
      _secret = data['secret'],
      expires = DateTime.parse(data['expiresAt']),
      interval = Duration(milliseconds: data['pollAfterMs']);
  final String id, code, _secret;
  final DateTime expires;
  final Duration interval;
  Uri approval(Uri origin) =>
      origin.replace(path: '/pair', queryParameters: {'id': id});
}

String draftKey() {
  final random = Random.secure();
  return base64UrlEncode(List.generate(24, (_) => random.nextInt(256)));
}

typedef PdfStyles = ({Map<String, String> themes, Map<String, String> fonts});

typedef SavedMessage = ({
  String kind,
  String to,
  String subject,
  String body,
  String revision,
});

class LiveApi {
  LiveApi(String server, {http.Client? client})
    : origin = serverOrigin(server),
      _client = client ?? http.Client();
  final Uri origin;
  final http.Client _client;
  void close() => _client.close();

  /// Only a public request scope crosses the JS boundary. The browser sends
  /// its HttpOnly cookie on same-origin requests automatically.
  Future<Device> browserSession() async {
    final request = http.Request(
      'GET',
      origin.resolve('/api/browser/v1/session'),
    )..followRedirects = false;
    final reply = await _client
        .send(request)
        .then(http.Response.fromStream)
        .timeout(const Duration(seconds: 20));
    if (reply.statusCode != 200) {
      throw LiveError(
        reply.statusCode == 401
            ? 'Sign in to continue.'
            : 'Could not open this browser session.',
        reply.statusCode,
      );
    }
    final data = jsonDecode(utf8.decode(reply.bodyBytes));
    if (data is! Json ||
        data['id'] is! String ||
        !RegExp(r'^web_[a-f0-9]{32}$').hasMatch(data['id'])) {
      throw const LiveError('Invalid browser session.');
    }
    return Device._browser(origin, data['id']);
  }

  Future<String> testNotificationChannel(
    Device device,
    Json body,
    String key,
  ) async {
    final result = await _request(
      'POST',
      'notification-test',
      device: device,
      browserOnly: true,
      body: body,
      headers: {'Idempotency-Key': key},
      expectedStatuses: {200},
    );
    final status = result['status'];
    if (result.length != 1 ||
        status is! String ||
        !const {'SENT', 'FAILED', 'UNKNOWN'}.contains(status)) {
      throw const LiveError('Test delivery could not be confirmed.');
    }
    return status;
  }

  Future<Json> notificationChannels(Device device) => _request(
    'GET',
    'notification-channels',
    device: device,
    browserOnly: true,
    expectedStatuses: {200},
  );

  Future<void> saveNotificationChannel(
    Device device,
    Json body,
    String key,
  ) async {
    await _request(
      'POST',
      'notification-channels',
      device: device,
      browserOnly: true,
      body: body,
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
    );
  }

  Future<Json> notificationLog(Device device) => _request(
    'GET',
    'notification-log',
    device: device,
    browserOnly: true,
    expectedStatuses: {200},
  );

  Future<String> webhookSigningKey(
    Device device,
    String id,
    String revision,
  ) async {
    final data = await _request(
      'POST',
      'webhook-key',
      device: device,
      browserOnly: true,
      body: {'id': id, 'revision': revision, 'confirm': true},
      expectedStatuses: {200},
    );
    final value = data['secret'];
    if (data.length != 1 ||
        value is! String ||
        !RegExp(r'^whsec_[A-Za-z0-9_-]{43}$').hasMatch(value)) {
      throw const LiveError('Could not read the signing key.');
    }
    return value;
  }

  Future<void> rotateWebhookSigningKey(
    Device device,
    Json body,
    String key,
  ) async {
    await _request(
      'POST',
      'webhook-key/rotate',
      device: device,
      browserOnly: true,
      body: body,
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
    );
  }

  Future<Json> notificationPreferences(Device device) => _request(
    'GET',
    'notification-preferences',
    device: device,
    browserOnly: true,
    expectedStatuses: {200},
  );

  Future<void> saveNotificationPreferences(
    Device device,
    Json body,
    String key,
  ) async {
    await _request(
      'POST',
      'notification-preferences',
      device: device,
      browserOnly: true,
      body: body,
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
    );
  }

  Future<Json> writingGuidance(Device device) => _request(
    'GET',
    'writing-guidance',
    device: device,
    browserOnly: true,
    expectedStatuses: {200},
  );

  Future<void> saveWritingGuidance(Device device, Json body, String key) async {
    await _request(
      'POST',
      'writing-guidance',
      device: device,
      browserOnly: true,
      body: body,
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
    );
  }

  Future<Json> writingSettings(Device device) => _request(
    'GET',
    'writing-settings',
    device: device,
    browserOnly: true,
    expectedStatuses: {200},
  );

  Future<void> saveWritingSettings(Device device, Json body, String key) async {
    await _request(
      'POST',
      'writing-settings',
      device: device,
      browserOnly: true,
      body: body,
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
    );
  }

  Future<List<Json>> connectedApps(Device device) async {
    final data = await _request(
      'GET',
      'tokens',
      device: device,
      browserOnly: true,
    );
    return (data['items'] as List).cast<Json>();
  }

  Future<void> disconnectApp(Device device, String id) async {
    if (!RegExp(r'^[A-Za-z0-9_-]{1,100}$').hasMatch(id)) {
      throw const LiveError('Invalid connection.');
    }
    await _request(
      'DELETE',
      'tokens/$id',
      device: device,
      browserOnly: true,
      expectedStatuses: {204},
    );
  }

  Future<Json> _request(
    String method,
    String path, {
    Device? device,
    Json? body,
    Map<String, String>? query,
    Map<String, String>? headers,
    Set<int>? expectedStatuses,
    bool browserOnly = false,
  }) async {
    if (browserOnly && device?.browser != true) {
      throw const LiveError('Use a signed-in browser to manage connections.');
    }
    if (device != null && device.origin != origin) {
      throw const LiveError('This connection belongs to another server.');
    }
    final url = origin.replace(
      path: browserOnly ? '/api/browser/v1/$path' : '/api/mobile/v1/$path',
      queryParameters: query,
    );
    final request = http.Request(method, url)..followRedirects = false;
    request.headers.addAll({
      if (device != null) ...device._credentials,
      if (body != null) 'Content-Type': 'application/json',
      ...?headers,
    });
    if (body != null) request.body = jsonEncode(body);
    final reply = await _client
        .send(request)
        .then(http.Response.fromStream)
        .timeout(const Duration(seconds: 20));
    final status = reply.statusCode;
    if (status < 200 || status >= 300) {
      throw LiveError(switch (status) {
        400 => 'Check the information you entered.',
        401 =>
          device?.browser == true
              ? 'Your session ended. Sign in again.'
              : 'This connection expired or was revoked. Pair again.',
        403 => 'Access denied. Check the permissions in Vitae.',
        404 =>
          'Not found. Check the server address or refresh your applications.',
        409 => 'This record changed. Refresh before trying again.',
        410 => 'The code expired. Start a new pairing.',
        429 => 'Too many attempts. Wait a minute and try again.',
        _ => 'Vitae is unavailable. Check the server and try again.',
      }, status);
    }
    if (expectedStatuses != null && !expectedStatuses.contains(status)) {
      throw LiveError('Vitae returned an unexpected response.', status);
    }
    if (status == 204) return {};
    return jsonDecode(utf8.decode(reply.bodyBytes)) as Json;
  }

  Future<Pairing> start() async => Pairing(
    await _request('POST', 'pairings', body: {'deviceName': 'Vitae mobile'}),
  );
  Future<Device?> poll(Pairing pairing) async {
    final path = 'pairings/${pairing.id}';
    final data = await _request(
      'GET',
      path,
      headers: {'X-Dossier-Pairing-Secret': pairing._secret},
    );
    if (data['status'] == 'PENDING') return null;
    if (data['status'] != 'APPROVED') {
      throw const LiveError('Pairing ended. Request a new code.', 410);
    }
    final result = await _request(
      'POST',
      '$path/exchange',
      body: {'secret': pairing._secret},
    );
    return Device(origin, result['token']);
  }

  Future<Json> session(Device device) =>
      _request('GET', 'session', device: device);
  Future<void> revoke(Device device) async {
    await _request('DELETE', 'session', device: device);
  }

  Future<Map<String, String>> profiles(Device device) async {
    final data = await _request('GET', 'profiles', device: device);
    return {
      for (final item in data['items'])
        item['id'] as String: item['name'] as String,
    };
  }

  Future<LiveDashboard> dashboard(Device device, String profile) async =>
      LiveDashboard.fromJson(
        await _request(
          'GET',
          'dashboard',
          device: device,
          query: {'profileId': profile},
        ),
        profile,
      );

  Future<({List<Json> items, String? next})> savedMail(
    Device device,
    String profile,
    bool unlinked,
    String? after,
  ) async {
    final data = await _request(
      'GET',
      'inbox/messages',
      device: device,
      query: {
        'profileId': profile,
        'view': unlinked ? 'unlinked' : 'linked',
        'after': ?after,
      },
    );
    if (data['profileId'] != profile) {
      throw const FormatException('Inbox scope changed.');
    }
    final items = _decodeRequiredList<Json>(data['items'], (item) {
      if ((item['applicationId'] == null) != unlinked ||
          item['id'] is! String ||
          item['revision'] is! String ||
          item['handled'] is! bool ||
          item['subject'] is! String ||
          item['body'] is! String ||
          item['from'] is! String ||
          DateTime.tryParse(item['sentAt'] as String) == null) {
        throw const FormatException('Invalid message.');
      }
      return item as Json;
    });
    return (items: items, next: data['nextCursor'] as String?);
  }

  Future<void> manageMail(
    Device device,
    String profile,
    Json message,
    String action,
    ApplicationItem? app,
    String key, {
    ApplicationItem? source,
  }) async {
    await _request(
      'POST',
      'inbox/messages',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: {
        'id': message['id'],
        'revision': message['revision'],
        'action': action,
        'applicationId': ?app?.id,
        'applicationRevision': ?app?.revision,
        'sourceId': ?source?.id,
        'sourceRevision': ?source?.revision,
      },
    );
  }

  Future<String> positionScore(
    Device device,
    String profile,
    Position job, {
    String? key,
  }) async {
    final data = await _request(
      key == null ? 'GET' : 'POST',
      'positions/${Uri.encodeComponent(job.id)}/score',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': ?key},
      body: key == null ? null : {'revision': job.revision},
      expectedStatuses: {200},
    );
    final score = data['score'];
    return switch (data['status']) {
      'DONE' when score is int && score >= 0 && score <= 100 => '$score% match',
      'RUNNING' || 'QUEUED' => 'Scoring in progress. Check status later.',
      _ => 'Score unconfirmed. No automatic retry.',
    };
  }

  Future<PortalResult> portalSearch(
    Device device,
    String profile,
    String key,
    Json? query,
  ) async {
    final data = await _request(
      query == null ? 'GET' : 'POST',
      'positions/search',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      body: query,
      expectedStatuses: {200},
    );
    if (!const [
          'QUEUED',
          'RUNNING',
          'FAILED',
          'DONE',
        ].contains(data['status']) ||
        data['found'] is! int ||
        (data['found'] as int) < 0 ||
        (data.containsKey('more') && data['more'] is! bool)) {
      throw const FormatException('Invalid search result.');
    }
    return (
      status: data['status'] as String,
      found: data['found'] as int,
      more: data['status'] == 'DONE' && data['more'] == true,
    );
  }

  Future<List<InboxHeader>> inbox(Device device, String profile) async {
    final data = await _request(
      'GET',
      'inbox',
      device: device,
      query: {'profileId': profile},
    );
    return _decodeRequiredList<InboxHeader>(
      data['items'],
      (item) => (
        applicationId: item['applicationId'] as String,
        subject: item['subject'] as String,
        sentAt: DateTime.parse(item['sentAt'] as String).toLocal(),
      ),
    );
  }

  Future<List<ApplicationItem>> applications(
    Device device,
    String profile,
  ) async {
    final rows = <String, ApplicationItem>{};
    final seen = <String>{};
    String? cursor;
    do {
      final page = await _request(
        'GET',
        'applications',
        device: device,
        query: {'profileId': profile, 'limit': '100', 'cursor': ?cursor},
      );
      for (final row in page['items']) {
        final item = _application(row, profile);
        rows[item.id] = item;
      }
      cursor = page['nextCursor'];
      if (cursor != null && !seen.add(cursor)) {
        throw const LiveError('Could not complete sync. Refresh to retry.');
      }
    } while (cursor != null);
    return rows.values.toList();
  }

  Future<ActivityData> activity(
    Device device,
    String profile,
    String app, {
    String? roleAfter,
    String? historyAfter,
  }) async {
    final data = await _request(
      'GET',
      'applications/${Uri.encodeComponent(app)}/activity',
      device: device,
      query: {
        'profileId': profile,
        'roleAfter': ?roleAfter,
        'historyAfter': ?historyAfter,
      },
    );
    if (data['profileId'] != profile || data['applicationId'] != app) {
      throw const LiveError(
        'Application scope changed. Reopen the application.',
      );
    }
    String when(String value) {
      final date = DateTime.parse(value).toLocal();
      return '${formatLongDate(date)} · ${formatClock(date)}';
    }

    final continuation = data['historyAfter'] as String?;
    if (continuation != null &&
        (!RegExp(r'^[1-9][0-9]{0,9}\.[a-f0-9]{64}$').hasMatch(continuation) ||
            continuation == historyAfter)) {
      throw const FormatException('Invalid history continuation.');
    }
    final entries = <ActivityEntry>[];
    ActivityEntry? nextRound;
    for (final group in ['notes', 'rounds', 'events']) {
      final rows = data[group] as List;
      if (rows.length > 50) {
        throw const FormatException('Too many activity entries.');
      }
      if (group == 'rounds' && rows.isEmpty && data['nextRound'] != null) {
        if (data['nextRound'] != 1) {
          throw const FormatException('Invalid first interview round.');
        }
        nextRound = (
          kind: 'NEXT_ROUND',
          title: 'Round 1',
          text: '',
          id: null,
          revision: null,
          details: (place: '', people: '', minutes: null),
          created: null,
          prep: const [],
        );
      }
      for (final row in rows.cast<Json>()) {
        if (group == 'events') {
          entries.add((
            title: '${row['from']} → ${row['to']}',
            text: when(row['at']),
            id: null,
            revision: null,
            kind: 'EVENT',
            details: null,
            created: null,
            prep: const [],
          ));
          continue;
        }
        final round = group == 'rounds';
        if (round &&
            row['prep'] is List &&
            (row['prep'] as List).length > 100) {
          throw const FormatException('Too many checklist items.');
        }
        if (round && identical(row, rows.first) && data['nextRound'] != null) {
          final number = data['nextRound'] as int;
          if (number < 2 ||
              number != (row['round'] as int) + 1 ||
              row['at'] == null) {
            throw const FormatException('Invalid next interview round.');
          }
          nextRound = (
            kind: 'NEXT_ROUND',
            title: 'Round $number',
            text: '',
            id: row['id'] as String,
            revision: row['revision'] as String,
            details: (place: '', people: '', minutes: null),
            created: null,
            prep: const [],
          );
        }
        final List<ActivityPrep> prep = round
            ? _decodeList<ActivityPrep>(row['prep'], (value) {
                    final item = value as Json;
                    final text = item['text'];
                    final why = item['why'];
                    final done = item['done'];
                    final doneAt = item['doneAt'];
                    if (text is! String ||
                        why is! String ||
                        done is! bool ||
                        doneAt != null &&
                            (doneAt is! String ||
                                !_isRegenerationTimestamp(doneAt))) {
                      throw const FormatException('Invalid round preparation.');
                    }
                    return (
                      text: text,
                      why: why,
                      done: done,
                      doneAt: doneAt == null ? null : when(doneAt as String),
                    );
                  }) ??
                  const <ActivityPrep>[]
            : const <ActivityPrep>[];
        final created = round ? null : row['created'] as String;
        final title = round
            ? [
                'Round ${row['round']}',
                if (row['at'] != null) when(row['at']),
                if (row['minutes'] != null) '${row['minutes']} min',
                row['place'] as String,
                row['people'] as String,
              ].where((line) => line.isNotEmpty).join('\n')
            : 'Private note · ${when(row['created'])}';
        entries.add((
          title: title,
          text: row['text'] as String,
          id: row['id'] as String,
          revision: row['revision'] as String,
          kind: round ? 'ROUND' : 'NOTE',
          created: created,
          prep: prep,
          details: round
              ? (
                  place: row['place'] as String,
                  people: row['people'] as String,
                  minutes: row['minutes'] as int?,
                )
              : null,
        ));
      }
    }
    return (
      revision: data['revision'] as String,
      entries: entries,
      historyAfter: continuation,
      requirementsCheck: data['requirementsCheck'] as String?,
      nextRound: nextRound,
      skillRoles: {
        for (final role in (data['skillRoles'] as List? ?? const []))
          role['handle'] as String: role['label'] as String,
      },
      match:
          _decodeList<SavedRequirement>(
            data['match'],
            (row) => SavedRequirement.fromJson(row as Json),
          ) ??
          const [],
      offer: data['offer'] == null
          ? null
          : LiveOffer.fromJson(data['offer'] as Json),
    );
  }

  Future<void> tickPrep(
    Device device,
    String profile,
    String app,
    String revision,
    ActivityEntry round,
    int index,
    bool done,
    String key,
  ) async {
    if (round.kind != 'ROUND' ||
        round.id == null ||
        round.revision == null ||
        index < 0 ||
        index >= round.prep.length) {
      throw const LiveError('This preparation item is no longer available.');
    }
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(app)}/activity',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: {
        'kind': 'TICK_PREP',
        'revision': revision,
        'id': round.id,
        'itemRevision': round.revision,
        'index': index,
        'done': done,
      },
    );
  }

  Future<void> deleteNote(
    Device device,
    String profile,
    String app,
    String revision,
    ActivityEntry note,
    String key,
  ) => _changeNote(device, profile, app, revision, note, key, 'DELETE_NOTE');

  Future<void> restoreNote(
    Device device,
    String profile,
    String app,
    String revision,
    ActivityEntry note,
    String key,
  ) => _changeNote(device, profile, app, revision, note, key, 'RESTORE_NOTE');

  Future<void> _changeNote(
    Device device,
    String profile,
    String app,
    String revision,
    ActivityEntry note,
    String key,
    String kind,
  ) async {
    if (note.kind != 'NOTE' ||
        note.id == null ||
        note.revision == null ||
        note.created == null) {
      throw const LiveError('This private note is no longer available.');
    }
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(app)}/activity',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: {
        'kind': kind,
        'revision': revision,
        'id': note.id,
        'itemRevision': note.revision,
        'text': note.text,
        'created': note.created,
      },
    );
  }

  Future<void> editDetails(
    Device device,
    String profile,
    ApplicationItem item,
    Map<String, String> changes,
    String key,
  ) async {
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(item.id)}/details',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: {'revision': item.revision, 'changes': changes},
    );
  }

  Future<void> addMatchSkill(
    Device device,
    String profile,
    String app,
    ActivityData data,
    int index,
    String role,
    String evidence,
    String key,
  ) async {
    final item = data.match[index];
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(app)}/activity',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: {
        'kind': 'ADD_SKILL',
        'revision': data.revision,
        'text': item.requirement,
        'skill': {
          'index': index,
          'name': item.addable,
          if (role.isNotEmpty) 'role': role,
          if (role.isNotEmpty && evidence.isNotEmpty) 'evidence': evidence,
        },
      },
    );
  }

  Future<void> changeGap(
    Device device,
    String profile,
    String app,
    String revision,
    SavedRequirement item,
    String key,
  ) async {
    if (item.result != 'gap') {
      throw const LiveError('Only a gap can be marked.');
    }
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(app)}/activity',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: {
        'kind': item.knownGapId == null ? 'MARK_GAP' : 'FORGET_GAP',
        'revision': revision,
        'id': ?item.knownGapId,
        'text': item.requirement,
      },
    );
  }

  Future<void> saveOffer(
    Device device,
    String profile,
    String app,
    ActivityData data,
    Map<String, String> terms,
    String key,
  ) async {
    final offer = data.offer!;
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(app)}/activity',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: {
        'kind': 'OFFER',
        'revision': data.revision,
        'id': ?offer.id,
        'itemRevision': ?offer.revision,
        'offer': terms,
      },
    );
  }

  Future<void> saveActivity(
    Device device,
    String profile,
    String app,
    String revision,
    ActivityEntry? entry,
    String text,
    String key,
    Json? details,
  ) async {
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(app)}/activity',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: {
        'revision': revision,
        'kind': entry?.kind ?? 'NOTE',
        'id': ?entry?.id,
        'itemRevision': ?entry?.revision,
        'details': ?details,
        'text': text,
      },
    );
  }

  Future<CandidatePage> candidates(
    Device device,
    String profile,
    String? after,
  ) async {
    final data = await _request(
      'GET',
      'agent-candidates',
      device: device,
      query: {'profileId': profile, 'after': ?after},
    );
    final items = _decodeRequiredList<AgentCandidate>(
      data['items'],
      (row) => AgentCandidate.fromJson(row as Json),
    );
    final next = data['nextCursor'] as String?;
    if (data['profileId'] != profile ||
        items.length > 20 ||
        next != null &&
            (items.isEmpty || items.last.id != next || next == after)) {
      throw const FormatException('Invalid candidate page.');
    }
    return (items: items, next: next);
  }

  Future<void> prepareCandidate(
    Device device,
    String profile,
    AgentCandidate candidate,
  ) async {
    await _request(
      'POST',
      'agent-candidates/${candidate.id}/prepare',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': draftKey()},
      expectedStatuses: {204},
      body: {'revision': candidate.revision},
    );
  }

  Future<LanguageList> languages(Device device, String profile) async {
    final data = await _request(
      'GET',
      'profile/languages',
      device: device,
      query: {'profileId': profile},
    );
    _expectProjectionFields(data, const {'profileId', 'revision', 'items'});
    final revision = data['revision'] as String;
    final ids = <String>{};
    final items = _decodeRequiredList<ProfileLanguage>(data['items'], (value) {
      final row = value as Json;
      _expectProjectionFields(row, const {'id', 'name', 'level'});
      final id = row['id'] as String;
      final level = row['level'] as String;
      if (id.isEmpty || !ids.add(id) || !languageLevels.containsKey(level)) {
        throw const FormatException('Invalid language.');
      }
      return (id: id, name: row['name'] as String, level: level);
    });
    if (data['profileId'] != profile ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        items.length > 1000) {
      throw const FormatException('Invalid language list.');
    }
    return (revision: revision, items: items);
  }

  Future<void> changeLanguage(
    Device device,
    String profile,
    String revision,
    String action, {
    String? id,
    String? name,
    String? level,
  }) async {
    await _request(
      'POST',
      'profile/languages',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': draftKey()},
      expectedStatuses: {204},
      body: {
        'revision': revision,
        'confirmShared': true,
        'action': action,
        'id': ?id,
        'name': ?name,
        'level': ?level,
      },
    );
  }

  Future<ResumePhoto> photo(Device device, String profile) async {
    final data = await _request(
      'GET',
      'profile/photo',
      device: device,
      query: {'profileId': profile},
    );
    _expectProjectionFields(data, const {
      'profileId',
      'revision',
      'src',
      'onResumes',
    });
    final revision = data['revision'] as String;
    final src = data['src'] as String;
    if (data['profileId'] != profile ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        src.length > 700000 ||
        src.isNotEmpty &&
            !RegExp(
              r'^data:image/(jpeg|png|webp);base64,[A-Za-z0-9+/]+={0,2}$',
            ).hasMatch(src)) {
      throw const FormatException('Invalid resume photo.');
    }
    return (revision: revision, src: src, onResumes: data['onResumes'] as bool);
  }

  Future<void> savePhoto(
    Device device,
    String profile,
    String revision,
    String action, {
    String? src,
    bool? onResumes,
    String? key,
    String? removalKey,
  }) async {
    await _request(
      'POST',
      'profile/photo',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key ?? draftKey()},
      expectedStatuses: {204},
      body: {
        'revision': revision,
        'confirmShared': true,
        'action': action,
        'src': ?src,
        'onResumes': ?onResumes,
        'removalKey': ?removalKey,
      },
    );
  }

  Future<({String revision, Json fields})> basics(
    Device device,
    String profile,
  ) async {
    final data = await _request(
      'GET',
      'profile/basics',
      device: device,
      query: {'profileId': profile},
    );
    _expectProjectionFields(data, const {'profileId', 'revision', 'basics'});
    final fields = data['basics'] as Json;
    final revision = data['revision'] as String;
    _expectProjectionFields(fields, const {
      'headline',
      'summary',
      'name',
      'email',
      'phone',
      'dob',
      'address',
      'city',
      'country',
      'showAge',
      'links',
    });
    if (data['profileId'] != profile ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        fields['showAge'] is! bool ||
        fields['links'] is! List ||
        (fields['links'] as List).length > 8 ||
        fields.entries.any(
          (e) => e.key != 'links' && e.key != 'showAge' && e.value is! String,
        )) {
      throw const FormatException('Invalid profile basics.');
    }
    for (final link in fields['links'] as List) {
      _expectProjectionFields(link as Json, const {'label', 'url'});
      if (link['label'] is! String || link['url'] is! String) {
        throw const FormatException('Invalid profile link.');
      }
    }
    return (revision: revision, fields: fields);
  }

  Future<void> saveBasics(
    Device device,
    String profile,
    String revision,
    Json changes,
    bool shared,
    String key,
  ) async {
    await _request(
      'POST',
      'profile/basics',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: {
        'revision': revision,
        'changes': changes,
        if (shared) 'confirmShared': true,
      },
    );
  }

  Future<SkillList> skills(Device device, String profile) async {
    final data = await _request(
      'GET',
      'profile/skills',
      device: device,
      query: {'profileId': profile},
    );
    _expectProjectionFields(data, const {'profileId', 'revision', 'items'});
    return _skillList(data, profile);
  }

  Future<SkillOrder> skillOrder(Device device, String profile) async {
    final data = await _request(
      'GET',
      'profile/skills/order',
      device: device,
      query: {'profileId': profile},
    );
    _expectProjectionFields(data, const {
      'profileId',
      'revision',
      'items',
      'order',
    });
    final order = data['order'] as String;
    if (order != 'manual' && order != 'relevance') {
      throw const FormatException('Invalid skill order.');
    }
    return (list: _skillList(data, profile), order: order);
  }

  Future<void> saveSkillOrder(
    Device device,
    String profile,
    String revision,
    String order,
    List<int>? positions,
  ) async {
    await _request(
      'POST',
      'profile/skills/order',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': draftKey()},
      expectedStatuses: {204},
      body: {'revision': revision, 'order': order, 'positions': ?positions},
    );
  }

  SkillList _skillList(Json data, String profile) {
    final revision = data['revision'] as String;
    final items = _decodeRequiredList<ProfileSkill>(data['items'], (value) {
      final row = value as Json;
      _expectProjectionFields(row, const {'name', 'group'});
      return (name: row['name'] as String, group: row['group'] as String);
    });
    if (data['profileId'] != profile ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        items.length > 1000) {
      throw const FormatException('Invalid skill list.');
    }
    return (revision: revision, items: items);
  }

  Future<void> changeSkill(
    Device device,
    String profile,
    String revision,
    String action,
    ProfileSkill skill, {
    String? fromGroup,
  }) async {
    await _request(
      'POST',
      'profile/skills',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': draftKey()},
      expectedStatuses: {204},
      body: {
        'revision': revision,
        'action': action,
        if (action == 'RENAME_GROUP')
          'fromGroup': fromGroup
        else
          'name': skill.name,
        if (action != 'REMOVE') 'group': skill.group,
      },
    );
  }

  Future<AgentPage> agentDrafts(
    Device device,
    String profile,
    String? after,
  ) async {
    final data = await _request(
      'GET',
      'agent-drafts',
      device: device,
      query: {'profileId': profile, 'after': ?after},
    );
    if (data['profileId'] != profile) {
      throw const LiveError('Profile changed. Reopen the queue.');
    }
    final items = _decodeRequiredList<AgentDraft>(
      data['items'],
      (row) => AgentDraft.fromJson(row as Json),
    );
    final next = data['nextCursor'] as String?;
    if (items.length > 20 ||
        next != null &&
            (items.isEmpty || next != items.last.id || next == after)) {
      throw const FormatException('Invalid review page.');
    }
    return (items: items, next: next);
  }

  Future<Map<String, List<DocumentUnit>>> agentDocuments(
    Device device,
    String profile,
    AgentDraft draft,
  ) async {
    final data = await _request(
      'GET',
      'agent-drafts/${draft.id}/documents',
      device: device,
      query: {'profileId': profile},
    );
    if (data['profileId'] != profile ||
        data['candidateId'] != draft.id ||
        data['applicationId'] != draft.applicationId ||
        data['revision'] != draft.revision ||
        data['applicationRevision'] != draft.applicationRevision) {
      throw const LiveError('Draft changed. Refresh the queue.');
    }
    final documents = data['documents'] as Json;
    if (documents.length != draft.documents || documents.isEmpty) {
      throw const FormatException('Document list changed.');
    }
    return documents.map((kind, raw) {
      final units = _decodeRequiredList<DocumentUnit>(
        raw,
        (row) => DocumentUnit.fromJson(row as Json),
      );
      if (!const ['RESUME', 'COVER_LETTER', 'EMAIL'].contains(kind) ||
          units.isEmpty ||
          units.length > 500) {
        throw const FormatException('Invalid draft content.');
      }
      return MapEntry(kind, units);
    });
  }

  Future<void> decideAgentDraft(
    Device device,
    String profile,
    AgentDraft draft,
    bool approve,
  ) async {
    final body = {
      'applicationId': draft.applicationId,
      'revision': draft.revision,
      'applicationRevision': draft.applicationRevision,
      'decision': approve ? 'approve' : 'dismiss',
    };
    // A draft can only be decided once at these revisions. Reopening it
    // after a timeout must recover the same key without saving draft text.
    final scope = jsonEncode([
      'agent-review-v1',
      device.origin.origin,
      device.deviceId,
      profile,
      draft.id,
      body,
    ]);
    final key = sha256.convert(utf8.encode(scope)).toString();
    await _request(
      'POST',
      'agent-drafts/${draft.id}',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: {204},
      body: body,
    );
  }

  Future<PositionPage> positions(
    Device device,
    String profile, {
    required bool saved,
    String? after,
  }) async {
    final data = await _request(
      'GET',
      'positions',
      device: device,
      query: {'profileId': profile, 'saved': '$saved', 'after': ?after},
    );
    final items = _decodeRequiredList<Position>(
      data['items'],
      (row) => Position.fromJson(row as Json),
    );
    final next = data['nextCursor'] as String?;
    if (items.length > 20 ||
        next != null &&
            (next == after || items.isEmpty || next != items.last.id)) {
      throw const FormatException('Invalid position page.');
    }
    return (items: items, next: next);
  }

  Future<void> savePosition(Device device, String profile, Position job) async {
    await _request(
      'POST',
      'positions/${Uri.encodeComponent(job.id)}/save',
      device: device,
      query: {'profileId': profile},
      body: {'revision': job.revision},
      expectedStatuses: {204},
    );
  }

  Future<void> unsavePosition(
    Device device,
    String profile,
    Position job,
  ) async {
    await _request(
      'POST',
      'positions/${Uri.encodeComponent(job.id)}/unsave',
      device: device,
      query: {'profileId': profile},
      body: {'revision': job.revision},
      expectedStatuses: {204},
    );
  }

  Future<ApplicationItem> create(
    Device device,
    String profile,
    String company,
    String role,
    String key, {
    Position? position,
  }) async => _application(
    await _request(
      'POST',
      'applications',
      device: device,
      headers: {'Idempotency-Key': key},
      body: {
        'company': company,
        'role': role,
        'profileId': profile,
        'status': 'DRAFT',
        if (position != null) ...{
          'positionId': position.id,
          'positionRevision': position.revision,
        },
      },
    ),
    profile,
  );

  Future<ApplicationItem> move(
    Device device,
    String profile,
    ApplicationItem item,
    DossierStage stage, {
    String? sentVia,
  }) async => _application(
    await _request(
      'PATCH',
      'applications/${Uri.encodeComponent(item.id)}/status',
      device: device,
      body: {
        'profileId': profile,
        'expectedUpdatedAt': item.revision,
        'status': stage.name.toUpperCase(),
        'sentVia': ?sentVia,
      },
    ),
    profile,
  );

  String _documentPath(String applicationId, DocumentKind kind) =>
      'applications/${Uri.encodeComponent(applicationId)}/documents/${Uri.encodeComponent(kind.wireName)}';

  Future<List<DocumentSummary>> documents(
    Device device,
    String profile,
    String applicationId,
  ) async {
    final data = await _request(
      'GET',
      'applications/${Uri.encodeComponent(applicationId)}/documents',
      device: device,
      query: {'profileId': profile},
    );
    return _decodeRequiredList<DocumentSummary>(
      data['items'],
      (value) => DocumentSummary.fromJson(value as Json),
    );
  }

  Future<DocumentDetail> document(
    Device device,
    String profile,
    String applicationId,
    DocumentKind kind, {
    bool parts = false,
    bool undo = false,
  }) async => DocumentDetail.fromJson(
    await _request(
      'GET',
      _documentPath(applicationId, kind),
      device: device,
      query: {
        'profileId': profile,
        if (parts) 'parts': 'true',
        if (undo) 'undo': 'true',
      },
    ),
  );

  Future<List<VersionSummary>> versions(
    Device device,
    String profile,
    String applicationId,
    DocumentKind kind,
  ) async {
    final data = await _request(
      'GET',
      '${_documentPath(applicationId, kind)}/versions',
      device: device,
      query: {'profileId': profile},
    );
    return _decodeRequiredList<VersionSummary>(
      data['items'],
      (value) => VersionSummary.fromJson(value as Json),
    );
  }

  Future<VersionDetail> version(
    Device device,
    String profile,
    String applicationId,
    DocumentKind kind,
    String versionId,
  ) async => VersionDetail.fromJson(
    await _request(
      'GET',
      '${_documentPath(applicationId, kind)}/versions/${Uri.encodeComponent(versionId)}',
      device: device,
      query: {'profileId': profile},
    ),
  );

  Future<PdfStyles> pdfStyles(
    Device device,
    String profile,
    String application,
  ) async {
    final data = await _request(
      'GET',
      'applications/${Uri.encodeComponent(application)}/pdf-styles',
      device: device,
      query: {'profileId': profile},
    );
    return (
      themes: _pdfChoices(data['themes']),
      fonts: _pdfChoices(data['fonts']),
    );
  }

  Map<String, String> _pdfChoices(dynamic rows) {
    final result = <String, String>{};
    for (final item in rows as List) {
      final id = item['id'] as String;
      final name = item['name'] as String;
      if (!RegExp(r'^[a-zA-Z0-9_-]{1,100}$').hasMatch(id) ||
          result.containsKey(id) ||
          name.trim().isEmpty) {
        throw const FormatException('Invalid PDF option.');
      }
      result[id] = name;
    }
    return result;
  }

  Future<Uint8List> exportPdf(
    Device device,
    String profile,
    String application,
    DocumentDetail detail, {
    Map<String, String> style = const {},
  }) async => (await documentPdf(
    device,
    profile,
    application,
    detail,
    style: style,
  )).bytes;

  Future<PdfDownload> documentPdf(
    Device device,
    String profile,
    String application,
    DocumentDetail detail, {
    Map<String, String> style = const {},
  }) async {
    if (device.origin != origin || detail.kind == DocumentKind.email) {
      throw const FormatException('Invalid export scope.');
    }
    final url = origin.replace(
      path: '/api/mobile/v1/${_documentPath(application, detail.kind)}/pdf',
      queryParameters: {
        ...style,
        'profileId': profile,
        'revision': detail.revision,
      },
    );
    return _pdfDownload(
      device,
      url,
      letter: detail.kind == DocumentKind.coverLetter,
    );
  }

  Future<BasePdf> baseResumePdf(Device device, String profile) {
    if (device.origin != origin ||
        !RegExp(r'^[a-zA-Z0-9_-]{1,100}$').hasMatch(profile)) {
      throw const FormatException('Invalid export scope.');
    }
    return _pdfDownload(
      device,
      origin.replace(
        path: '/api/mobile/v1/profile/resume.pdf',
        queryParameters: {'profileId': profile},
      ),
    );
  }

  Future<PdfArchive> pdfArchive(
    Device device,
    String profile,
    Future<void> cancel,
  ) async {
    if (device.origin != origin ||
        !RegExp(r'^[a-zA-Z0-9_-]{1,100}$').hasMatch(profile)) {
      throw const FormatException('Invalid export scope.');
    }
    final abort = Completer<void>();
    void stop() {
      if (!abort.isCompleted) abort.complete();
    }

    unawaited(cancel.then((_) => stop()));
    final deadline = Timer(const Duration(seconds: 155), stop);
    final url = origin.replace(
      path: '/api/mobile/v1/profile/documents.zip',
      queryParameters: {'profileId': profile},
    );
    final request = http.AbortableRequest(
      'GET',
      url,
      abortTrigger: abort.future,
    )..followRedirects = false;
    request.headers.addAll(device._credentials);
    try {
      final response = await _client.send(request);
      final filename = RegExp(
        r'(?:^|;\s*)filename="(dossier-pdfs-\d{4}-\d{2}-\d{2}\.zip)"(?:;|$)',
      ).firstMatch(response.headers['content-disposition'] ?? '')?.group(1);
      final size = response.contentLength;
      if (response.statusCode != 200) {
        response.stream.listen(null).cancel().ignore();
        throw LiveError(switch (response.statusCode) {
          404 => 'No tailored PDFs are available for this profile.',
          409 => 'A document changed during export. Prepare a new ZIP.',
          413 => 'This export is too large. Download individual PDFs instead.',
          429 => 'Another export is running. Try again when it finishes.',
          _ => 'Could not export the PDFs. Refresh your profile and try again.',
        }, response.statusCode);
      }
      if (filename == null ||
          response.headers['content-type'] != 'application/zip' ||
          size == null ||
          size < 52 ||
          size > 32 * 1024 * 1024) {
        response.stream.listen(null).cancel().ignore();
        throw const FormatException('Invalid ZIP headers.');
      }
      final buffer = BytesBuilder(copy: false);
      await for (final chunk in response.stream) {
        if (abort.isCompleted || buffer.length + chunk.length > size) {
          throw const FormatException('Invalid ZIP length.');
        }
        buffer.add(chunk);
      }
      final bytes = buffer.takeBytes();
      if (abort.isCompleted || bytes.length != size) {
        throw const FormatException('Incomplete ZIP.');
      }
      // Standalone archives are single-disk, without a ZIP comment or ZIP64.
      final data = ByteData.sublistView(bytes);
      final end = size - 22;
      final count = data.getUint16(end + 10, Endian.little);
      final offset = data.getUint32(end + 16, Endian.little);
      if (data.getUint32(0) != 0x504b0304 ||
          data.getUint32(end) != 0x504b0506 ||
          count < 1 ||
          count > 100 ||
          count != data.getUint16(end + 8, Endian.little) ||
          data.getUint32(end + 4) != 0 ||
          data.getUint16(end + 20) != 0 ||
          offset < 30 ||
          offset + 46 * count > end ||
          offset + data.getUint32(end + 12, Endian.little) != end) {
        throw const FormatException('Incomplete ZIP directory.');
      }
      _checkPdfEntries(data, offset, count, end);
      return (bytes: bytes, filename: filename, count: count);
    } finally {
      deadline.cancel();
      stop();
    }
  }

  // The server writes uncompressed PDFs with a signed data descriptor. Check
  // each directory record against its local entry before offering the file.
  static void _checkPdfEntries(ByteData data, int offset, int count, int end) {
    int u16(int i) => data.getUint16(i, Endian.little);
    int u32(int i) => data.getUint32(i, Endian.little);
    const bad = FormatException('Invalid ZIP entry.');
    var local = 0, record = offset;
    for (var i = 0; i < count; i++) {
      if (record + 46 > end ||
          u32(record) != 0x02014b50 ||
          local + 30 > offset ||
          u32(local) != 0x04034b50 ||
          u32(record + 42) != local ||
          u16(record + 34) != 0 ||
          u16(record + 10) != 0 ||
          u16(local + 8) != 0 ||
          u16(record + 8) != u16(local + 6) ||
          !const {8, 0x808}.contains(u16(local + 6))) {
        throw bad;
      }
      final size = u32(record + 24);
      final length = u16(record + 28);
      final start = local + 30 + length + u16(local + 28);
      final descriptor = start + size;
      if (size < 10 ||
          size > 16 * 1024 * 1024 ||
          size != u32(record + 20) ||
          length != u16(local + 26) ||
          length > 512 ||
          record + 46 + length > end ||
          descriptor + 16 > offset ||
          u32(start) != 0x46445025 ||
          data.getUint8(start + 4) != 45 ||
          u32(descriptor) != 0x08074b50 ||
          u32(descriptor + 4) != u32(record + 16) ||
          u32(descriptor + 8) != size ||
          u32(descriptor + 12) != size) {
        throw bad;
      }
      for (var j = 0; j < length; j++) {
        if (data.getUint8(local + 30 + j) != data.getUint8(record + 46 + j)) {
          throw bad;
        }
      }
      final name = utf8.decode(
        Uint8List.sublistView(data, local + 30, local + 30 + length),
      );
      final parts = name.split('/');
      if (parts.length != 2 ||
          !name.endsWith('.pdf') ||
          parts.any(
            (part) =>
                part.isEmpty ||
                part.startsWith('.') ||
                RegExp(r'[\\:*?"<>|\x00-\x1f\x7f]').hasMatch(part),
          )) {
        throw bad;
      }
      local = descriptor + 16;
      record += 46 + length + u16(record + 30) + u16(record + 32);
    }
    if (local != offset || record != end) throw bad;
  }

  Future<PdfDownload> _pdfDownload(
    Device device,
    Uri url, {
    bool letter = false,
  }) async {
    final request = http.Request('GET', url)..followRedirects = false;
    request.headers.addAll(device._credentials);
    final response = await _client
        .send(request)
        .timeout(const Duration(seconds: 30));
    final bytes = BytesBuilder(copy: false);
    final chunks = StreamIterator(response.stream);
    try {
      while (await chunks.moveNext().timeout(const Duration(seconds: 20))) {
        final chunk = chunks.current;
        if (response.statusCode != 200 ||
            response.headers['content-type'] != 'application/pdf' ||
            bytes.length + chunk.length > 16 * 1024 * 1024) {
          throw const FormatException('Export unavailable.');
        }
        bytes.add(chunk);
      }
    } catch (_) {
      chunks.cancel().ignore();
      rethrow;
    }
    final data = bytes.takeBytes();
    if (data.length < 10 ||
        String.fromCharCodes(data, 0, 5) != '%PDF-' ||
        !String.fromCharCodes(
          data,
          data.length - 10,
        ).trimRight().endsWith('%%EOF')) {
      throw const FormatException('Incomplete PDF.');
    }
    var filename = letter ? 'Cover letter.pdf' : 'Resume.pdf';
    final encoded = RegExp(
      r"filename\*=UTF-8''([^;]+)",
    ).firstMatch(response.headers['content-disposition'] ?? '')?.group(1);
    if (encoded != null && encoded.length <= 1500) {
      try {
        final name = Uri.decodeComponent(encoded);
        if (name.endsWith('.pdf') &&
            name.trim() == name &&
            !name.startsWith('.') &&
            utf8.encode(name).length <= 255 &&
            !RegExp(
              r'[/\\:*?"<>|\x00-\x1f\x7f\u202a-\u202e\u2066-\u2069]',
            ).hasMatch(name) &&
            !RegExp(
              r'^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³]) *\.',
              caseSensitive: false,
            ).hasMatch(name)) {
          filename = name;
        }
      } on FormatException {
        // Retain the local filename if the server supplied invalid UTF-8.
      } on ArgumentError {
        // Invalid percent encoding.
      }
    }
    return (bytes: data, filename: filename);
  }

  Future<ReplyDraft?> openReply(
    Device device,
    String profile,
    String application,
  ) async {
    final data = await _request(
      'GET',
      'applications/$application/gmail/draft',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: const {200},
    );
    _expectProjectionFields(data, const {'draft'});
    return data['draft'] == null ? null : ReplyDraft(data['draft'] as Json);
  }

  Future<ReplyReview?> reviewReply(
    Device device,
    String profile,
    String application,
    ReplyDraft draft, {
    ReplyReview? approved,
  }) async {
    final data = await _request(
      'POST',
      'applications/$application/gmail/reply',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: const {200},
      body: {
        'emailId': draft.emailId,
        'revision': draft.revision,
        if (approved != null) 'confirmation': approved.confirmation,
      },
    );
    if (approved == null) return ReplyReview(data, draft);
    _expectProjectionFields(data, const {'status'});
    if (data['status'] != 'SENT') {
      throw const FormatException('Delivery unconfirmed.');
    }
    return null;
  }

  Future<DeliveryReview?> delivery(
    Device device,
    String profile,
    String application,
    String kind, {
    String? confirmation,
  }) async {
    final data = await _request(
      'POST',
      'applications/$application/gmail/delivery',
      device: device,
      query: {'profileId': profile},
      body: {'kind': kind, 'confirmation': ?confirmation},
      expectedStatuses: const {200},
    );
    if (confirmation == null) return DeliveryReview(data);
    _expectProjectionFields(data, const {'status'});
    if (data['status'] != 'SENT') {
      throw const FormatException('Delivery unconfirmed.');
    }
    return null;
  }

  Future<bool> replySent(
    Device device,
    String profile,
    String application,
    String receipt, {
    bool delivery = false,
  }) async {
    if (!RegExp(r'^[a-f0-9]{64}$').hasMatch(receipt)) {
      throw const FormatException('Invalid receipt.');
    }
    final data = await _request(
      'GET',
      'applications/$application/gmail/${delivery ? 'delivery' : 'reply'}/$receipt',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: const {200},
    );
    _expectProjectionFields(data, const {'status'});
    return data['status'] == 'SENT';
  }

  Future<void> saveReply(
    Device device,
    String profile,
    String application,
    ReplyDraft draft,
    String text,
  ) async {
    final data = await _request(
      'POST',
      'applications/$application/gmail/draft',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: const {200},
      body: {
        'emailId': draft.emailId,
        'revision': draft.revision,
        'body': text,
      },
    );
    _expectProjectionFields(data, const {'applied'});
    if (data['applied'] != true) {
      throw const FormatException('Draft save unconfirmed.');
    }
  }

  Future<void> setInterviewDate(
    Device device,
    String profile,
    String application,
    String revision,
    String key,
    DateTime? previous,
    DateTime? at,
  ) async {
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(application)}/interview-date',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: const {204},
      body: {
        'revision': revision,
        'previous': previous?.toUtc().toIso8601String(),
        'at': at?.toUtc().toIso8601String(),
      },
    );
  }

  Future<InterviewReview?> scheduleInterview(
    Device device,
    String profile,
    String application,
    String revision,
    DateTime start, {
    InterviewReview? approved,
    DateTime? previous,
    bool remove = false,
  }) async {
    if (remove && previous == null) {
      throw const FormatException('Missing interview.');
    }
    final data = await _request(
      'POST',
      'applications/$application/calendar/${previous == null ? 'schedule' : 'change'}',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: const {200},
      body: {
        'revision': revision,
        'start': start.toUtc().toIso8601String(),
        if (previous != null) ...{
          'previous': previous.toUtc().toIso8601String(),
          'operation': remove ? 'delete' : 'move',
        },
        if (approved != null) 'confirmation': approved.confirmation,
      },
    );
    if (approved == null) return InterviewReview(data);
    _expectProjectionFields(data, const {'applied'});
    if (data['applied'] != true) {
      throw const FormatException('Interview unconfirmed.');
    }
    return null;
  }

  Future<List<String>> linkedActivity(
    Device device,
    String profile,
    String application, {
    required bool calendar,
  }) async {
    final data = await _request(
      'GET',
      'applications/$application/${calendar ? 'calendar' : 'gmail'}',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: const {200},
    );
    String date(dynamic value) =>
        DateTime.parse(value as String).toLocal().toString().substring(0, 16);
    if (calendar) {
      _expectProjectionFields(data, const {'event'});
      final event = data['event'] as Json?;
      if (event == null) return [];
      _expectProjectionFields(event, const {'start', 'end', 'place'});
      return ['${date(event['start'])} ${event['place'] as String}'.trim()];
    }
    _expectProjectionFields(data, const {'items'});
    return (data['items'] as List).cast<Json>().map((item) {
      _expectProjectionFields(item, const {'sentAt', 'subject', 'direction'});
      return '${date(item['sentAt'])} · ${item['direction'] == 'INCOMING' ? 'Received' : 'Sent'}\n${item['subject'] as String}';
    }).toList();
  }

  Future<DocumentAIResult> startDocumentAI(
    Device device,
    String profile,
    String applicationId,
    DocumentKind kind,
    String revision,
    String key, {
    DocumentDetail? original,
    String? instruction,
    String? targetUnitId,
    bool writeEmail = false,
  }) async {
    if (writeEmail &&
            (kind != DocumentKind.email ||
                instruction != null ||
                targetUnitId != null) ||
        !writeEmail && kind == DocumentKind.email && original == null ||
        targetUnitId != null &&
            (original?.units?.any((u) => u.id == targetUnitId) != true ||
                !canRefineUnit(kind, targetUnitId)) ||
        !writeEmail && (original == null) != (instruction == null) ||
        (original != null && original.kind != kind)) {
      throw const FormatException('Invalid document request.');
    }
    return DocumentAIResult(
      await _request(
        'POST',
        '${_documentPath(applicationId, kind)}/ai',
        device: device,
        query: {'profileId': profile},
        headers: {'Idempotency-Key': key},
        expectedStatuses: const {200, 202},
        body: {
          'operation': writeEmail
              ? 'writeEmail'
              : original == null
              ? 'generate'
              : targetUnitId == null
              ? 'refine'
              : 'refineUnit',
          'targetUnitId': ?targetUnitId,
          'expectedApplicationRevision': revision,
          'original': original == null
              ? null
              : {'id': original.id, 'revision': original.revision},
          'request': ?instruction,
        },
      ),
    );
  }

  Future<DocumentAIResult> documentAIReceipt(
    Device device,
    String profile,
    String applicationId,
    DocumentKind kind,
    String key,
  ) async {
    if (!RegExp(r'^[!-~]{16,128}$').hasMatch(key)) {
      throw const FormatException('Invalid document receipt.');
    }
    return DocumentAIResult(
      await _request(
        'GET',
        '${_documentPath(applicationId, kind)}/ai',
        device: device,
        query: {'profileId': profile},
        headers: {'Idempotency-Key': key},
        expectedStatuses: const {200},
      ),
    );
  }

  Future<DocumentAIResult> documentAIStatus(
    Device device,
    String profile,
    String applicationId,
    DocumentKind kind,
    String jobId,
  ) async {
    if (!RegExp(r'^[A-Za-z0-9_-]{1,100}$').hasMatch(jobId)) {
      throw const FormatException('Invalid job ID.');
    }
    final result = DocumentAIResult(
      await _request(
        'GET',
        '${_documentPath(applicationId, kind)}/ai/$jobId',
        device: device,
        query: {'profileId': profile},
        expectedStatuses: const {200},
      ),
    );
    if (result.jobId != jobId) throw const FormatException('Job changed.');
    return result;
  }

  Future<DocumentChatPage> documentMessages(
    Device device,
    String profile,
    String applicationId,
    String? before,
  ) async {
    final data = await _request(
      'GET',
      'applications/${Uri.encodeComponent(applicationId)}/document-chat',
      device: device,
      query: {'profileId': profile, 'before': ?before},
    );
    final items = _decodeRequiredList<DocumentMessage>(
      data['items'],
      (v) => DocumentMessage.fromJson(v as Json),
    );
    final next = data['before'] as String?;
    if (items.length > 50 ||
        items.map((m) => m.id).toSet().length != items.length ||
        next != null &&
            (items.isEmpty || next != items.last.id || next == before)) {
      throw const FormatException('Invalid chat page.');
    }
    return (items: items, before: next);
  }

  Future<DocumentAIResult> checkRequirements(
    Device device,
    String profile,
    String applicationId,
    String key, {
    String? revision,
  }) async {
    if (!RegExp(r'^[!-~]{16,128}$').hasMatch(key)) {
      throw const FormatException('Invalid requirements request.');
    }
    return DocumentAIResult(
      await _request(
        revision == null ? 'GET' : 'POST',
        'applications/${Uri.encodeComponent(applicationId)}/requirements-check',
        device: device,
        query: {'profileId': profile},
        headers: {'Idempotency-Key': key},
        body: revision == null
            ? null
            : {'expectedApplicationRevision': revision, 'confirm': true},
        expectedStatuses: revision == null ? const {200} : const {200, 202},
      ),
    );
  }

  Future<DocumentAIResult> interviewPreparation(
    Device device,
    String profile,
    String applicationId,
    String key, {
    String? revision,
    ActivityEntry? round,
  }) async {
    if (!RegExp(r'^[!-~]{16,128}$').hasMatch(key) ||
        round != null &&
            (revision == null ||
                round.kind != 'ROUND' ||
                round.id == null ||
                round.revision == null)) {
      throw const FormatException('Invalid interview request.');
    }
    return DocumentAIResult(
      await _request(
        revision == null ? 'GET' : 'POST',
        'applications/${Uri.encodeComponent(applicationId)}/interview-preparation',
        device: device,
        query: {'profileId': profile},
        headers: {'Idempotency-Key': key},
        body: revision == null
            ? null
            : {
                'expectedApplicationRevision': revision,
                'round': round == null
                    ? null
                    : {'id': round.id, 'revision': round.revision},
                'confirm': true,
              },
        expectedStatuses: revision == null ? const {200} : const {200, 202},
      ),
    );
  }

  Future<DocumentAIResult> documentChatRequest(
    Device device,
    String profile,
    String applicationId,
    String key, {
    String? revision,
    String? text,
    required bool refineSet,
    List<DocumentSummary>? originals,
  }) async {
    if ((text == null) != (revision == null) ||
        (refineSet && text != null) != (originals != null) ||
        originals != null &&
            (originals.length < 2 ||
                originals.length > 3 ||
                originals.map((d) => d.kind).toSet().length !=
                    originals.length ||
                originals.map((d) => d.id).toSet().length !=
                    originals.length) ||
        !RegExp(r'^[!-~]{16,128}$').hasMatch(key)) {
      throw const FormatException('Invalid document chat request.');
    }
    return DocumentAIResult(
      await _request(
        text == null ? 'GET' : 'POST',
        'applications/${Uri.encodeComponent(applicationId)}/document-chat/${refineSet ? "changes" : "questions"}',
        device: device,
        query: {'profileId': profile},
        headers: {'Idempotency-Key': key},
        body: text == null
            ? null
            : {
                'text': text,
                'expectedApplicationRevision': revision,
                if (originals != null) ...{
                  'confirm': true,
                  'originals': {
                    for (final d in originals)
                      d.kind.wireName: {'id': d.id, 'revision': d.revision},
                  },
                },
              },
        expectedStatuses: text == null ? const {200} : const {200, 202},
      ),
    );
  }

  Future<DocumentAIResult> writeMessage(
    Device device,
    String profile,
    String app,
    String key, {
    String? revision,
    String? kind,
    String? draftRevision,
  }) async {
    if ((revision == null) != (kind == null) ||
        revision == null && draftRevision != null ||
        !RegExp(r'^[!-~]{16,128}$').hasMatch(key)) {
      throw const FormatException('Invalid message request.');
    }
    return DocumentAIResult(
      await _request(
        revision == null ? 'GET' : 'POST',
        'applications/${Uri.encodeComponent(app)}/message-writing',
        device: device,
        query: {'profileId': profile},
        headers: {'Idempotency-Key': key},
        body: revision == null
            ? null
            : {
                'kind': kind,
                'expectedApplicationRevision': revision,
                'draftRevision': draftRevision,
                'confirm': true,
              },
        expectedStatuses: revision == null ? const {200} : const {200, 202},
      ),
    );
  }

  Future<SavedMessage?> applicationMessage(
    Device device,
    String profile,
    String app,
  ) async {
    final data = await _request(
      'GET',
      'applications/${Uri.encodeComponent(app)}/message-draft',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: const {200},
    );
    if (data['applicationId'] != app || data['profileId'] != profile) {
      throw const FormatException('Wrong application.');
    }
    if (!data.containsKey('draft') && !data.containsKey('revision')) {
      return null;
    }
    final draft = data['draft'];
    final revision = data['revision'];
    if (draft is! Json ||
        !const {
          'accept',
          'more',
          'decline',
          'follow-up',
        }.contains(draft['kind']) ||
        revision is! String ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        draft['subject'] is! String ||
        draft['body'] is! String ||
        draft['to'] is! String) {
      throw const FormatException('Invalid message.');
    }
    return (
      kind: draft['kind'] as String,
      to: draft['to'] as String,
      subject: draft['subject'] as String,
      body: draft['body'] as String,
      revision: revision,
    );
  }

  Future<void> changeApplicationMessage(
    Device device,
    String profile,
    String app,
    String key,
    Json change,
  ) async {
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(app)}/message-draft',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      body: change,
      expectedStatuses: const {204},
    );
  }

  Future<void> postingReply(
    Device device,
    String profile,
    String applicationId,
    String key,
    String revision,
    String text,
  ) async {
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(applicationId)}/document-chat/posting',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      body: {'text': text, 'expectedApplicationRevision': revision},
      expectedStatuses: const {204},
    );
  }

  Future<void> undoMessage(
    Device device,
    String profile,
    String applicationId,
    String key,
    DocumentMessage message,
  ) async {
    await _request(
      'POST',
      'applications/${Uri.encodeComponent(applicationId)}/document-chat',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      body: {
        'messageId': message.id,
        'revision': message.revision!,
        'confirm': true,
      },
      expectedStatuses: const {204},
    );
  }

  Future<void> restoreDocuments(
    Device device,
    String profile,
    String applicationId,
    String key,
    Json body,
  ) async {
    final ack = await _request(
      'POST',
      'applications/${Uri.encodeComponent(applicationId)}/document-restore',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': key},
      expectedStatuses: const {200},
      body: body,
    );
    if (ack.length != 1 || ack['applied'] != true) {
      throw const LiveError('Could not confirm the restore.');
    }
  }

  Future<void> changeDocument(
    Device device,
    String profile,
    String applicationId,
    DocumentDetail document, {
    required String applicationRevision,
    required String? latestVersionId,
    required String idempotencyKey,
    required Json change,
  }) async {
    final ack = await _request(
      'POST',
      '${_documentPath(applicationId, document.kind)}/changes',
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': idempotencyKey},
      expectedStatuses: const {200},
      body: {
        'documentId': document.id,
        'expectedApplicationRevision': applicationRevision,
        'expectedDocumentRevision': document.revision,
        'expectedLatestVersionId': latestVersionId,
        'change': change,
      },
    );
    if (ack.length != 1 || ack['applied'] != true) {
      throw const LiveError('Could not confirm this change.');
    }
  }

  String _regenerationPath(String applicationId, RegenerationKind kind) =>
      'applications/${Uri.encodeComponent(applicationId)}/documents/${kind.wireName}/regenerations';

  void _validateRegenerationUnit(RegenerationKind kind, String unitId) {
    if (!kind.allowsUnit(unitId)) {
      throw ArgumentError(
        'This document part cannot be regenerated on mobile.',
      );
    }
  }

  Future<RegenerationProjection> startRegeneration(
    Device device,
    String profile,
    String applicationId,
    RegenerationKind kind,
    String unitId,
    String expectedDocumentRevision,
    String idempotencyKey,
  ) async {
    _validateRegenerationUnit(kind, unitId);
    if (!_isRegenerationTimestamp(expectedDocumentRevision)) {
      throw ArgumentError('Choose a valid document revision.');
    }
    if (idempotencyKey.length < 16 ||
        idempotencyKey.length > 128 ||
        idempotencyKey.codeUnits.any((unit) => unit < 0x21 || unit > 0x7e)) {
      throw ArgumentError('Choose a valid idempotency key.');
    }
    final data = await _request(
      'POST',
      _regenerationPath(applicationId, kind),
      device: device,
      query: {'profileId': profile},
      headers: {'Idempotency-Key': idempotencyKey},
      body: {
        'unitId': unitId,
        'expectedDocumentRevision': expectedDocumentRevision,
      },
      expectedStatuses: const {200, 202},
    );
    return RegenerationProjection.fromJson(data);
  }

  Future<RegenerationProjection> getRegenerationStatus(
    Device device,
    String profile,
    String applicationId,
    RegenerationKind kind,
    String unitId,
    String jobId,
  ) async {
    _validateRegenerationUnit(kind, unitId);
    if (jobId.isEmpty || jobId.length > 100 || jobId.contains('/')) {
      throw ArgumentError('Choose a valid regeneration job.');
    }
    final projection = RegenerationProjection.fromJson(
      await _request(
        'GET',
        '${_regenerationPath(applicationId, kind)}/${Uri.encodeComponent(jobId)}',
        device: device,
        query: {'profileId': profile, 'unitId': unitId},
        expectedStatuses: const {200},
      ),
    );
    if (projection.jobId != jobId) {
      throw const FormatException('Regeneration job scope mismatch.');
    }
    return projection;
  }

  ApplicationItem _application(Json row, String profile) {
    if (row['profileId'] != profile) {
      throw const LiveError(
        'Unexpected application profile. Refresh to retry.',
      );
    }
    DateTime? date(String field) =>
        row[field] == null ? null : DateTime.parse(row[field]).toLocal();
    return ApplicationItem(
      id: row['id'],
      company: row['company'],
      storedRole: row['role'] as String,
      role: (row['role'] as String).trim().isEmpty
          ? (row['title'] ?? 'Untitled application')
          : row['role'],
      stage: DossierStage.values.byName(
        (row['status'] as String).toLowerCase(),
      ),
      revision: row['revision'] as String,
      location: row['location'],
      mode: row['mode'],
      salary: row['salary'],
      postingUrl: row['postingUrl'],
      sentAt: date('sentAt'),
      deadline: date('deadline'),
      interviewAt: date('nextInterviewAt'),
    );
  }
}
