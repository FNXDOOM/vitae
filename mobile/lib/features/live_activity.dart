import 'package:flutter/material.dart';
import '../data/live_api.dart';
import '../data/regeneration_attempt_store.dart';
import 'live_offer.dart';
import 'live_match.dart';

enum _ActivityActionKind { tickPrep, deleteNote }

class _PendingActivityAction {
  const _PendingActivityAction({
    required this.kind,
    required this.revision,
    required this.entry,
    required this.key,
    this.index,
    this.done,
  });

  final _ActivityActionKind kind;
  final String revision;
  final ActivityEntry entry;
  final String key;
  final int? index;
  final bool? done;
}

class LiveActivity extends StatefulWidget {
  const LiveActivity({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.app,
    required this.canChange,
    this.canDeleteNote = false,
    this.canTickPrep = false,
    this.prepare = false,
    this.prepareStatus = false,
    this.checkRequirements = false,
    this.requirementsStatus = false,
    this.attempts,
  });
  final LiveApi api;
  final Device device;
  final String profile, app;
  final bool canChange;
  final bool canDeleteNote, canTickPrep;
  final bool prepare, prepareStatus;
  final bool checkRequirements, requirementsStatus;
  final RegenerationAttemptStore? attempts;
  @override
  State<LiveActivity> createState() => _LiveActivityState();
}

class _LiveActivityState extends State<LiveActivity> {
  ActivityData? data;
  final pages = <String?>[null];
  bool busy = true, editing = false, conflict = false;
  String? error, key;
  ActivityEntry? selected;
  bool editingOffer = false;
  bool viewingMatch = false;
  String text = '';
  String place = '', people = '', minutes = '';
  _PendingActivityAction? pendingAction;
  _PendingActivityAction? deletedNote;
  RegenerationAttemptRecord? preparation;
  String? preparationMessage;
  bool preparationBlocked = false;
  RegenerationAttemptStore get preparationStore =>
      (widget.attempts ?? RegenerationAttemptStore()).forDocuments(
        device: widget.device,
        profile: widget.profile,
        application: widget.app,
      );
  bool get canDelete => widget.canChange && widget.canDeleteNote;
  bool get canTick => widget.canChange && widget.canTickPrep;
  bool get actionBlocked => busy || conflict || pendingAction != null;
  int get duration =>
      minutes.trim().isEmpty ? 0 : int.tryParse(minutes.trim()) ?? -1;
  bool get validDuration =>
      minutes.trim().isEmpty || (duration >= 1 && duration <= 1440);
  bool get canSave {
    final details = selected?.details;
    if (busy || conflict || !widget.canChange) return false;
    if (details == null) {
      return text.trim().isNotEmpty &&
          text.trim() != selected?.text &&
          text.trim().length <= 5000;
    }
    return validDuration &&
        place.length <= 300 &&
        people.length <= 2000 &&
        text.trim().length <= 10000 &&
        (selected?.kind == 'NEXT_ROUND' ||
            text.trim() != selected?.text ||
            details.place != place ||
            details.people != people ||
            (details.minutes ?? 0) != duration);
  }

  @override
  void initState() {
    super.initState();
    load();
  }

  Future<void> load() async {
    try {
      final result = await widget.api.activity(
        widget.device,
        widget.profile,
        widget.app,
        historyAfter: pages.last,
      );
      if ((widget.prepareStatus || widget.requirementsStatus) &&
          pages.length == 1 &&
          mounted) {
        try {
          final records = await preparationStore.readAll();
          if (!mounted) return;
          preparation = records
              .where(
                (r) => r.scope.matchesDevice(
                  widget.device,
                  widget.profile,
                  widget.app,
                ),
              )
              .firstOrNull;
          preparationBlocked = false;
        } catch (_) {
          preparationBlocked = true;
        }
      }
      if (mounted) {
        setState(() {
          data = result;
          busy = false;
          conflict = false;
          error = null;
          final pending = pendingAction;
          if (pending != null) {
            if (pending.kind == _ActivityActionKind.tickPrep) {
              final round = result.entries
                  .where(
                    (entry) =>
                        entry.kind == 'ROUND' && entry.id == pending.entry.id,
                  )
                  .firstOrNull;
              final index = pending.index!;
              if (round != null &&
                  index < round.prep.length &&
                  round.prep[index].done == pending.done) {
                pendingAction = null;
              } else {
                error =
                    'Checklist update was not applied. Retry the same update or reload to check.';
              }
            } else if (!result.entries.any(
              (entry) => entry.kind == 'NOTE' && entry.id == pending.entry.id,
            )) {
              deletedNote = pending;
              pendingAction = null;
            } else {
              error =
                  'Note deletion was not applied. Retry the same action or reload to check.';
            }
          }
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          busy = false;
          conflict = pages.length > 1;
          error = conflict
              ? 'History changed or could not load. Reload from the newest page.'
              : 'Could not load activity. Close and reopen this view.';
        });
      }
    }
  }

  Future<void> runActivityRequest(
    ActivityData activity, {
    bool requirements = false,
  }) async {
    bool canStart() =>
        widget.canChange &&
        (requirements
            ? widget.checkRequirements && activity.requirementsCheck == 'READY'
            : widget.prepare);
    bool canCheck() =>
        requirements ? widget.requirementsStatus : widget.prepareStatus;
    final kind = requirements
        ? RegenerationKind.requirements
        : RegenerationKind.interview;
    if (actionBlocked ||
        !canCheck() ||
        preparationBlocked ||
        pages.length != 1) {
      return;
    }
    final saved = preparation;
    final device = widget.device;
    final profile = widget.profile;
    final app = widget.app;
    final api = widget.api;
    bool current() =>
        mounted &&
        identical(widget.api, api) &&
        identical(widget.device, device) &&
        widget.profile == profile &&
        widget.app == app &&
        canCheck();
    final round = activity.entries
        .where((entry) => entry.kind == 'ROUND')
        .firstOrNull;
    if (saved == null) {
      if (!canStart()) return;
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          scrollable: true,
          title: requirements
              ? const Text('Check requirements again?')
              : Text(
                  'Prepare ${round?.title.split('\n').first.toLowerCase() ?? 'round 1'}?',
                ),
          content: requirements
              ? const Text(
                  'Your scoring provider will receive the posting and your current profile details, including experience, skills, education, profile facts, location, job levels and workplace preferences. A new match replaces the saved one only if the check finds requirements. Your documents stay unchanged.',
                )
              : Text(
                  'Your AI provider will receive your profile, application facts, job requirements and interview details, including names and location. Private notes stay in Vitae. '
                  '${round == null ? 'This creates your first round when the checklist is ready.' : 'This replaces the checklist and clears its ticks.'}',
                ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: Text(requirements ? 'Run check' : 'Create checklist'),
            ),
          ],
        ),
      );
      if (confirmed != true ||
          !current() ||
          !canStart() ||
          activity != data ||
          actionBlocked) {
        return;
      }
    } else if (saved.scope.kind != kind ||
        saved.phase != RegenerationAttemptPhase.starting &&
            saved.phase != RegenerationAttemptPhase.pending) {
      return;
    }
    final store = preparationStore;
    final record =
        saved ??
        RegenerationAttemptRecord(
          scope: RegenerationAttemptScope.fromDevice(
            device,
            profile,
            app,
            kind,
            requirements ? 'checkRequirements' : 'prepareInterview',
          ),
          expectedDocumentRevision: activity.revision,
          idempotencyKey: draftKey(),
          jobId: null,
          phase: RegenerationAttemptPhase.starting,
        );
    setState(() {
      busy = true;
      preparationMessage = null;
    });
    try {
      if (saved == null) {
        final actual = await store.create(record);
        if (!current()) return;
        setState(() => preparation = actual);
        if (!identical(record, actual) || !canStart()) {
          return;
        }
      } else if (saved.phase == RegenerationAttemptPhase.starting) {
        await store.checkDocumentStart(saved, isCurrent: current);
      } else {
        await store.reconcilePending(saved, isCurrent: current);
      }
      if (!current()) return;
      final DocumentAIResult result;
      try {
        result = requirements
            ? await api.checkRequirements(
                device,
                profile,
                app,
                record.idempotencyKey,
                revision: saved == null ? activity.revision : null,
              )
            : await api.interviewPreparation(
                device,
                profile,
                app,
                record.idempotencyKey,
                revision: saved == null ? activity.revision : null,
                round: saved == null ? round : null,
              );
      } on LiveError catch (refusal) {
        if (saved != null) rethrow;
        await store.rejectDocumentStart(record, refusal);
        if (current()) {
          setState(() {
            preparation = null;
            error = requirements && refusal.status == 409
                ? 'Refresh the application and check that the posting and profile job levels are saved.'
                : refusal.message;
            conflict = true;
          });
        }
        return;
      }
      if (!current()) return;
      if (record.jobId != null && record.jobId != result.jobId) {
        throw const FormatException('Activity job changed.');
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
        if (!current()) return;
        setState(() {
          preparation = null;
          data = null;
        });
        await load();
      } else {
        await store.update(next);
        if (current()) setState(() => preparation = next);
      }
    } catch (_) {
      if (current()) {
        setState(() {
          if (preparation == null) {
            preparationBlocked = true;
          } else {
            preparationMessage =
                'Could not confirm the request. Check the saved request again.';
          }
        });
      }
    } finally {
      if (current()) setState(() => busy = false);
    }
  }

  Widget activityRequestControl(ActivityData activity) {
    final saved = preparation;
    if (preparationBlocked) {
      return const Text(
        'Could not read saved requests. Reopen activity before starting a new request.',
      );
    }
    if (saved != null) {
      if (saved.scope.kind == RegenerationKind.requirements) {
        if (!widget.requirementsStatus) {
          return const Text(
            'Requirements lookup is unavailable. Reopen with the original connection.',
          );
        }
        if (saved.phase == RegenerationAttemptPhase.ambiguous) {
          return const Text(
            'Check outcome unknown. Review the saved match before taking further action.',
          );
        }
        if (saved.phase == RegenerationAttemptPhase.failed) {
          return const Text(
            'The check stopped before contacting the scoring provider. Your match is unchanged.',
          );
        }
        return Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (preparationMessage != null) Text(preparationMessage!),
            TextButton.icon(
              icon: const Icon(Icons.fact_check_outlined),
              onPressed: actionBlocked
                  ? null
                  : () => runActivityRequest(activity, requirements: true),
              label: Text(
                saved.phase == RegenerationAttemptPhase.starting
                    ? 'Find requirements request'
                    : 'Check requirements status',
              ),
            ),
          ],
        );
      }
      if (saved.scope.kind != RegenerationKind.interview) {
        return widget.prepare || widget.checkRequirements
            ? Text(
                saved.scope.kind == RegenerationKind.message
                    ? 'Check your draft request in Saved message.'
                    : 'Check the saved AI request in Documents before starting another request.',
              )
            : const SizedBox.shrink();
      }
      if (!widget.prepareStatus) {
        return const Text(
          'Interview lookup is unavailable. Reopen with the original connection.',
        );
      }
      if (saved.phase == RegenerationAttemptPhase.ambiguous) {
        return const Text(
          'Preparation outcome unknown. Review the saved checklist before taking further action.',
        );
      }
      if (saved.phase == RegenerationAttemptPhase.failed) {
        return const Text(
          'Preparation stopped before contacting your provider. Your checklist is unchanged.',
        );
      }
    } else if ((!widget.prepare && !widget.checkRequirements) ||
        !widget.canChange) {
      return const SizedBox.shrink();
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (preparationMessage != null) Text(preparationMessage!),
        if (saved == null &&
            widget.checkRequirements &&
            activity.requirementsCheck == 'LEVELS_REQUIRED')
          const Text('Set your job levels in Profile to check requirements.'),
        if (saved == null &&
            activity.requirementsCheck == 'READY' &&
            widget.requirementsStatus &&
            widget.checkRequirements)
          TextButton.icon(
            icon: const Icon(Icons.fact_check_outlined),
            onPressed: actionBlocked
                ? null
                : () => runActivityRequest(activity, requirements: true),
            label: Text(
              activity.match.isEmpty ? 'Check requirements' : 'Check again',
            ),
          ),
        if (widget.prepareStatus && (saved != null || widget.prepare))
          TextButton.icon(
            icon: const Icon(Icons.checklist),
            onPressed: actionBlocked
                ? null
                : () => runActivityRequest(activity),
            label: Text(
              saved == null
                  ? 'Prepare for interview'
                  : saved.phase == RegenerationAttemptPhase.starting
                  ? 'Find checklist request'
                  : 'Check checklist status',
            ),
          ),
      ],
    );
  }

  Future<void> reload() async {
    setState(() {
      if (conflict && pendingAction == null) pages.removeRange(1, pages.length);
      if (conflict) pendingAction = null;
      conflict = false;
      error = null;
      data = null;
      busy = true;
    });
    await load();
  }

  bool _isConflict(Object error) =>
      error is LiveError && [400, 401, 403, 404, 409].contains(error.status);

  Future<void> _togglePrep(
    ActivityData activity,
    ActivityEntry round,
    int index,
    bool done,
  ) async {
    if (!canTick || actionBlocked) return;
    await _performAction(
      _PendingActivityAction(
        kind: _ActivityActionKind.tickPrep,
        revision: activity.revision,
        entry: round,
        index: index,
        done: done,
        key: draftKey(),
      ),
    );
  }

  Future<void> _confirmDelete(ActivityData activity, ActivityEntry note) async {
    if (!canDelete || busy || conflict || pendingAction != null) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Delete private note?'),
        content: const Text(
          'This removes the note from this application. You can undo it here.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Delete note'),
          ),
        ],
      ),
    );
    if (confirmed != true || !mounted) return;
    await _performAction(
      _PendingActivityAction(
        kind: _ActivityActionKind.deleteNote,
        revision: activity.revision,
        entry: note,
        key: draftKey(),
      ),
    );
  }

  Future<void> _performAction(_PendingActivityAction command) async {
    if (busy || conflict) return;
    if (pendingAction != null && !identical(pendingAction, command)) return;
    if (command.kind == _ActivityActionKind.tickPrep ? !canTick : !canDelete) {
      return;
    }
    setState(() {
      busy = true;
      error = null;
      pendingAction = command;
    });
    try {
      switch (command.kind) {
        case _ActivityActionKind.tickPrep:
          await widget.api.tickPrep(
            widget.device,
            widget.profile,
            widget.app,
            command.revision,
            command.entry,
            command.index!,
            command.done!,
            command.key,
          );
        case _ActivityActionKind.deleteNote:
          await widget.api.deleteNote(
            widget.device,
            widget.profile,
            widget.app,
            command.revision,
            command.entry,
            command.key,
          );
      }
    } catch (e) {
      if (!mounted) return;
      final isConflict = _isConflict(e);
      setState(() {
        busy = false;
        conflict = isConflict;
        error = isConflict
            ? 'This activity changed or the action was denied. Reload before trying again.'
            : command.kind == _ActivityActionKind.tickPrep
            ? 'Checklist update unconfirmed. Retry the same update or reload to check.'
            : 'Note deletion unconfirmed. Retry the same action or reload to check.';
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      if (command.kind == _ActivityActionKind.deleteNote) {
        deletedNote = command;
      }
      pendingAction = null;
      data = null;
      busy = true;
      error = null;
      conflict = false;
    });
    await load();
  }

  Future<void> _restoreNote() async {
    final deleted = deletedNote;
    if (deleted == null || !canDelete || actionBlocked) return;
    setState(() {
      busy = true;
      error = null;
    });
    try {
      await widget.api.restoreNote(
        widget.device,
        widget.profile,
        widget.app,
        deleted.revision,
        deleted.entry,
        deleted.key,
      );
    } catch (e) {
      if (!mounted) return;
      final isConflict = _isConflict(e);
      setState(() {
        busy = false;
        conflict = isConflict;
        error = isConflict
            ? 'This activity changed or the undo was denied. Reload before trying again.'
            : 'Undo unconfirmed. Retry Undo or reload to check.';
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      deletedNote = null;
      data = null;
      busy = true;
      error = null;
      conflict = false;
    });
    await load();
  }

  void edit(ActivityEntry? entry) {
    setState(() {
      editing = true;
      selected = entry;
      text = entry?.text ?? '';
      place = entry?.details?.place ?? '';
      people = entry?.details?.people ?? '';
      minutes = entry?.details?.minutes?.toString() ?? '';
      key = null;
      error = null;
      conflict = false;
    });
  }

  Future<void> save() async {
    if (!canSave) return;
    setState(() {
      busy = true;
      error = null;
    });
    try {
      await widget.api.saveActivity(
        widget.device,
        widget.profile,
        widget.app,
        data!.revision,
        selected,
        text.trim(),
        key ??= draftKey(),
        selected?.details == null
            ? null
            : {'place': place, 'people': people, 'minutes': duration},
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        conflict =
            e is LiveError && [400, 401, 403, 404, 409].contains(e.status);
        error = conflict
            ? 'This edit was rejected. Copy your text and reopen the application.'
            : 'Save unconfirmed. Retry the same text or reopen to check.';
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      editing = false;
      data = null;
      key = null;
      text = '';
      selected = null;
    });
    await load();
  }

  @override
  Widget build(BuildContext context) {
    final activity = data;
    if (viewingMatch && activity != null) {
      return LiveMatch(
        items: activity.match,
        roles: activity.skillRoles,
        moreRoles: (after) async {
          final next = await widget.api.activity(
            widget.device,
            widget.profile,
            widget.app,
            roleAfter: after,
          );
          if (next.revision != activity.revision) {
            throw const LiveError('Application changed.');
          }
          return next.skillRoles;
        },
        addSkill: widget.canChange
            ? (index, role, evidence, key) => widget.api.addMatchSkill(
                widget.device,
                widget.profile,
                widget.app,
                activity,
                index,
                role,
                evidence,
                key,
              )
            : null,
        change: widget.canChange
            ? (item, key) => widget.api.changeGap(
                widget.device,
                widget.profile,
                widget.app,
                activity.revision,
                item,
                key,
              )
            : null,
        refresh: load,
        close: (refresh) {
          setState(() {
            viewingMatch = false;
            if (refresh) {
              error = null;
              data = null;
              busy = true;
            }
          });
          if (refresh) load();
        },
        loadError: error,
      );
    }
    if (editingOffer && activity != null) {
      return OfferEditor(
        data: activity,
        save: (terms, key) => widget.api.saveOffer(
          widget.device,
          widget.profile,
          widget.app,
          activity,
          terms,
          key,
        ),
        close: (refresh) {
          setState(() {
            editingOffer = false;
            if (refresh) {
              busy = true;
              data = null;
            }
          });
          if (refresh) load();
        },
      );
    }
    final round = selected?.details != null;
    final creatingRound = selected?.kind == 'NEXT_ROUND';
    return Scaffold(
      appBar: AppBar(
        leading: IconButton(
          tooltip: 'Close activity',
          icon: const Icon(Icons.close),
          onPressed: busy ? null : () => Navigator.pop(context),
        ),
        title: Text(
          editing
              ? (creatingRound
                    ? selected!.title
                    : round
                    ? 'Interview details'
                    : 'Private note')
              : 'Application activity',
        ),
      ),
      body: SafeArea(
        child: ListView(
          key: ValueKey(editing),
          padding: const EdgeInsets.all(20),
          children: [
            // Keep field indices stable when progress turns into an error.
            Column(
              children: [
                if (busy) const LinearProgressIndicator(),
                if (error != null)
                  Text(
                    error!,
                    style: TextStyle(
                      color: Theme.of(context).colorScheme.error,
                    ),
                  ),
                if (error != null && !busy && !editing)
                  TextButton(
                    onPressed: reload,
                    child: const Text('Reload activity'),
                  ),
                if (pendingAction case final pending? when !busy && !conflict)
                  TextButton(
                    onPressed: () => _performAction(pending),
                    child: Text(
                      pending.kind == _ActivityActionKind.tickPrep
                          ? 'Retry checklist update'
                          : 'Retry note deletion',
                    ),
                  ),
                if (deletedNote != null && !editing)
                  Card(
                    child: Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 12,
                        vertical: 4,
                      ),
                      child: Row(
                        children: [
                          const Expanded(child: Text('Private note deleted.')),
                          TextButton(
                            onPressed: canDelete && !actionBlocked
                                ? _restoreNote
                                : null,
                            child: const Text('Undo'),
                          ),
                        ],
                      ),
                    ),
                  ),
              ],
            ),
            if (editing) ...[
              if (round) ...[
                Text(
                  creatingRound
                      ? 'This round will have no date yet. All fields are optional. No calendar event or invitation will be created.'
                      : 'Changes stay in Vitae. Your calendar event and invitations won’t change.',
                ),
                TextFormField(
                  initialValue: place,
                  readOnly: key != null,
                  maxLength: 300,
                  decoration: const InputDecoration(labelText: 'Place'),
                  onChanged: (v) => setState(() => place = v),
                ),
                TextFormField(
                  initialValue: people,
                  readOnly: key != null,
                  maxLength: 2000,
                  maxLines: 3,
                  decoration: const InputDecoration(
                    labelText: 'People, one per line',
                  ),
                  onChanged: (v) => setState(() => people = v),
                ),
                TextFormField(
                  initialValue: minutes,
                  readOnly: key != null,
                  keyboardType: TextInputType.number,
                  decoration: InputDecoration(
                    labelText: 'Duration in minutes',
                    errorText: validDuration
                        ? null
                        : 'Enter 1–1440 or leave blank.',
                  ),
                  onChanged: (v) => setState(() => minutes = v),
                ),
              ],
              TextFormField(
                initialValue: text,
                readOnly: key != null,
                autofocus: !round,
                minLines: 4,
                maxLines: 12,
                maxLength: round ? 10000 : 5000,
                decoration: InputDecoration(
                  labelText: round ? 'Round notes' : 'Note text',
                ),
                onChanged: (value) => setState(() => text = value),
              ),
              FilledButton(
                onPressed: canSave ? save : null,
                child: Text(
                  key != null
                      ? 'Retry save'
                      : creatingRound
                      ? 'Create round'
                      : round
                      ? 'Save round'
                      : 'Save note',
                ),
              ),
              TextButton(
                onPressed: busy
                    ? null
                    : () {
                        setState(() {
                          editing = false;
                          error = null;
                          text = '';
                          selected = null;
                        });
                        if (key != null) {
                          setState(() {
                            busy = true;
                            data = null;
                          });
                          load();
                        }
                      },
                child: const Text('Discard and return'),
              ),
            ] else if (activity != null) ...[
              if ((widget.prepareStatus || widget.requirementsStatus) &&
                  pages.length == 1)
                activityRequestControl(activity),
              if (activity.offer case final offer?)
                OfferSummary(
                  offer: offer,
                  onEdit: widget.canChange && !actionBlocked
                      ? () => setState(() => editingOffer = true)
                      : null,
                ),
              if (activity.match.isNotEmpty)
                TextButton.icon(
                  icon: const Icon(Icons.checklist),
                  onPressed: actionBlocked
                      ? null
                      : () => setState(() => viewingMatch = true),
                  label: Text(coverageLabel(activity.match)),
                ),
              if (pages.length > 1 || activity.historyAfter != null)
                Wrap(
                  children: [
                    if (pages.length > 1)
                      TextButton(
                        onPressed: actionBlocked
                            ? null
                            : () {
                                pages.removeLast();
                                reload();
                              },
                        child: const Text('Newer activity'),
                      ),
                    if (activity.historyAfter != null)
                      TextButton(
                        onPressed: actionBlocked
                            ? null
                            : () {
                                pages.add(activity.historyAfter);
                                reload();
                              },
                        child: const Text('Older activity'),
                      ),
                  ],
                ),
              if (widget.canChange)
                TextButton.icon(
                  onPressed: actionBlocked ? null : () => edit(null),
                  icon: const Icon(Icons.add),
                  label: const Text('Add private note'),
                ),
              if (widget.canChange && activity.nextRound != null)
                TextButton.icon(
                  onPressed: actionBlocked
                      ? null
                      : () => edit(activity.nextRound),
                  icon: const Icon(Icons.add),
                  label: Text(
                    activity.nextRound!.id == null
                        ? 'Add the first round'
                        : 'Add the next round',
                  ),
                ),
              if (activity.entries.isEmpty) const Text('No activity yet.'),
              for (final entry in activity.entries) ...[
                const Divider(height: 28),
                Text(
                  entry.title,
                  style: Theme.of(context).textTheme.titleSmall,
                ),
                if (entry.text.isNotEmpty) SelectableText(entry.text),
                if (entry.kind == 'ROUND' && entry.prep.isNotEmpty)
                  for (var index = 0; index < entry.prep.length; index++)
                    CheckboxListTile(
                      key: ValueKey('prep-${entry.id}-$index'),
                      contentPadding: EdgeInsets.zero,
                      controlAffinity: ListTileControlAffinity.leading,
                      value: entry.prep[index].done,
                      onChanged: canTick && !actionBlocked
                          ? (done) {
                              if (done != null) {
                                _togglePrep(activity, entry, index, done);
                              }
                            }
                          : null,
                      title: Text(entry.prep[index].text),
                      subtitle: Text(
                        [
                          if (entry.prep[index].why.isNotEmpty)
                            entry.prep[index].why,
                          if (entry.prep[index].doneAt != null)
                            'Completed ${entry.prep[index].doneAt}',
                        ].join('\n'),
                      ),
                    ),
                if (widget.canChange && entry.id != null)
                  Align(
                    alignment: Alignment.centerLeft,
                    child: TextButton(
                      onPressed: actionBlocked ? null : () => edit(entry),
                      child: Text(
                        entry.kind == 'ROUND'
                            ? 'Edit interview details'
                            : 'Edit note',
                      ),
                    ),
                  ),
                if (canDelete && entry.kind == 'NOTE' && entry.id != null)
                  Align(
                    alignment: Alignment.centerLeft,
                    child: TextButton.icon(
                      onPressed: actionBlocked
                          ? null
                          : () => _confirmDelete(activity, entry),
                      icon: const Icon(Icons.delete_outline),
                      label: const Text('Remove note'),
                    ),
                  ),
              ],
            ],
          ],
        ),
      ),
    );
  }
}
