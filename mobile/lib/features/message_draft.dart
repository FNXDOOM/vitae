import 'package:flutter/material.dart';

import '../data/live_api.dart';
import '../data/regeneration_attempt_store.dart';

class MessageDraftDialog extends StatefulWidget {
  const MessageDraftDialog({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.app,
    required this.writable,
    required this.current,
    this.status = false,
    this.revision,
    this.kinds = const [],
    this.attempts,
  });

  final LiveApi api;
  final Device device;
  final String profile, app;
  final bool writable;
  final bool status;
  final String? revision;
  final List<String> kinds;
  final RegenerationAttemptStore? attempts;
  final bool Function() current;

  @override
  State<MessageDraftDialog> createState() => _MessageDraftDialogState();
}

class _MessageDraftDialogState extends State<MessageDraftDialog> {
  final subject = TextEditingController();
  final body = TextEditingController();
  SavedMessage? message;
  bool busy = true;
  String? error, confirm;
  RegenerationAttemptRecord? attempt;
  bool generated = false, loaded = false;
  RegenerationAttemptStore get store =>
      (widget.attempts ?? RegenerationAttemptStore()).forDocuments(
        device: widget.device,
        profile: widget.profile,
        application: widget.app,
      );
  ({String key, Json change})? pending;

  bool get dirty =>
      message != null &&
      (subject.text != message!.subject || body.text != message!.body);
  bool get current => mounted && widget.current();

  @override
  void initState() {
    super.initState();
    load();
  }

  @override
  void dispose() {
    subject.dispose();
    body.dispose();
    super.dispose();
  }

  Future<void> load() async {
    if (!current) return;
    setState(() {
      busy = true;
      error = null;
      loaded = false;
    });
    try {
      final saved = await widget.api.applicationMessage(
        widget.device,
        widget.profile,
        widget.app,
      );
      if (!current) return;
      message = saved;
      subject.text = saved?.subject ?? '';
      body.text = saved?.body ?? '';
      if (widget.status) {
        final records = await store.readAll();
        if (!current) return;
        attempt = records
            .where(
              (r) => r.scope.matchesDevice(
                widget.device,
                widget.profile,
                widget.app,
              ),
            )
            .firstOrNull;
      }
      loaded = true;
    } catch (e) {
      if (!current) return;
      error = e is LiveError ? e.message : 'Could not read the saved message.';
    } finally {
      if (current) setState(() => busy = false);
    }
  }

  static const labels = {
    'follow-up': 'Draft a follow-up',
    'accept': 'Draft an acceptance',
    'more': 'Ask for more',
    'decline': 'Decline politely',
  };

  Future<void> generate([String? kind]) async {
    if (!current ||
        !loaded ||
        busy ||
        dirty ||
        pending != null ||
        !widget.status) {
      return;
    }
    final saved = attempt;
    if (saved == null) {
      if (!widget.writable ||
          widget.revision == null ||
          !widget.kinds.contains(kind) ||
          generated) {
        return;
      }
      final yes = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          scrollable: true,
          title: Text('${labels[kind]}?'),
          content: Text(
            'Your AI provider will receive your name, headline, summary, application facts, job details and sent date${kind == "follow-up" ? "" : ", plus salary and start date"}. ${message == null ? "" : "This replaces your saved message. "}No email will be sent.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('Create draft'),
            ),
          ],
        ),
      );
      if (yes != true || !current || busy || dirty || attempt != null) return;
    } else if (saved.scope.kind != RegenerationKind.message ||
        saved.phase != RegenerationAttemptPhase.starting &&
            saved.phase != RegenerationAttemptPhase.pending) {
      return;
    }
    final storage = store;
    final record =
        saved ??
        RegenerationAttemptRecord(
          scope: RegenerationAttemptScope.fromDevice(
            widget.device,
            widget.profile,
            widget.app,
            RegenerationKind.message,
            'writeMessage',
          ),
          expectedDocumentRevision: widget.revision!,
          idempotencyKey: draftKey(),
          jobId: null,
          phase: RegenerationAttemptPhase.starting,
        );
    setState(() {
      busy = true;
      error = null;
    });
    try {
      if (saved == null) {
        final reserved = await storage.create(record);
        if (!current) return;
        attempt = reserved;
        if (!identical(record, reserved)) return;
      } else if (record.phase == RegenerationAttemptPhase.starting) {
        await storage.checkDocumentStart(record, isCurrent: () => current);
      } else {
        await storage.reconcilePending(record, isCurrent: () => current);
      }
      if (!current) return;
      final DocumentAIResult result;
      try {
        result = await widget.api.writeMessage(
          widget.device,
          widget.profile,
          widget.app,
          record.idempotencyKey,
          revision: saved == null ? widget.revision : null,
          kind: saved == null ? kind : null,
          draftRevision: saved == null ? message?.revision : null,
        );
      } on LiveError catch (refusal) {
        if (saved != null) rethrow;
        await storage.rejectDocumentStart(record, refusal);
        if (current) {
          attempt = null;
          error = refusal.message;
        }
        return;
      }
      if (!current) return;
      if (record.jobId != null && record.jobId != result.jobId) {
        throw const FormatException('Message job changed.');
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
        await storage.clear(next, result);
        if (!current) return;
        attempt = null;
        generated = true;
        message = null;
        subject.clear();
        body.clear();
        await load();
      } else {
        await storage.update(next);
        if (current) attempt = next;
      }
    } catch (_) {
      if (current) {
        if (attempt == null) loaded = false;
        error =
            'Could not confirm the draft request. Reopen Saved message to check.';
      }
    } finally {
      if (current) setState(() => busy = false);
    }
  }

  Widget generationControls() {
    final saved = attempt;
    if (saved == null) {
      if (!widget.writable || widget.revision == null || generated) {
        return const SizedBox.shrink();
      }
      return Wrap(
        children: [
          for (final kind in widget.kinds)
            TextButton(
              onPressed: () => generate(kind),
              child: Text(labels[kind]!),
            ),
        ],
      );
    }
    if (saved.scope.kind != RegenerationKind.message) {
      return const Text(
        'Check the existing AI request before drafting another message.',
      );
    }
    if (saved.phase == RegenerationAttemptPhase.failed) {
      return const Text('Drafting stopped before contacting your provider.');
    }
    if (saved.phase == RegenerationAttemptPhase.ambiguous) {
      return const Text('Draft outcome unknown. Review the saved message.');
    }
    return TextButton(
      onPressed: () => generate(),
      child: Text(
        saved.phase == RegenerationAttemptPhase.starting
            ? 'Find draft request'
            : 'Check draft status',
      ),
    );
  }

  Future<void> submit(String action) async {
    if (!current || busy || !widget.writable || message == null) return;
    final first = pending == null;
    if (first &&
        action == 'save' &&
        (subject.text.length > 500 || body.text.length > 20000)) {
      setState(
        () => error =
            'Use up to 500 characters for the subject and 20,000 for the message.',
      );
      return;
    }
    final request = pending ??= (
      key: draftKey(),
      change: {
        'action': action,
        'revision': message!.revision,
        if (action == 'save') ...{'subject': subject.text, 'body': body.text},
      },
    );
    setState(() {
      busy = true;
      confirm = null;
      error = null;
    });
    try {
      await widget.api.changeApplicationMessage(
        widget.device,
        widget.profile,
        widget.app,
        request.key,
        request.change,
      );
      if (!mounted || !widget.current()) return;
      Navigator.pop(context, switch (request.change['action']) {
        'save' => 'Message saved.',
        'discard' => 'Message discarded.',
        _ => 'Contact recorded.',
      });
    } catch (e) {
      if (!current) return;
      setState(() {
        busy = false;
        if (first &&
            e is LiveError &&
            const {400, 401, 403, 404, 409, 413, 422}.contains(e.status)) {
          pending = null;
          error = e.status == 409
              ? 'The draft changed or is busy. Copy your edits before reopening it.'
              : e.message;
        } else {
          error =
              'Vitae could not confirm the change. Retry the same request or reopen the message to check.';
        }
      });
    }
  }

  void close() {
    if (busy || !current) return;
    if (dirty || pending != null) {
      setState(() => confirm = 'close');
    } else {
      Navigator.pop(context, generated ? 'Draft saved.' : null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final draft = message;
    final locked =
        !widget.writable ||
        busy ||
        pending != null ||
        confirm != null ||
        !loaded ||
        (attempt?.scope.kind == RegenerationKind.message &&
            attempt?.phase != RegenerationAttemptPhase.failed);
    return PopScope<String>(
      canPop:
          !generated && !busy && !dirty && pending == null && confirm == null,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && !busy) {
          if (confirm != null) {
            setState(() => confirm = null);
          } else {
            close();
          }
        }
      },
      child: AlertDialog(
        scrollable: true,
        title: Text(switch (draft?.kind) {
          'follow-up' => 'Follow-up',
          'accept' => 'Offer acceptance',
          'more' => 'Offer negotiation',
          'decline' => 'Declining the offer',
          _ => 'Saved message',
        }),
        content: SizedBox(
          width: 460,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              if (busy) const LinearProgressIndicator(),
              if (draft == null && !busy && error == null)
                const Text('No saved follow-up or offer reply.'),
              if (draft != null) ...[
                SelectableText(
                  draft.to.isEmpty ? 'No recipient saved' : 'To: ${draft.to}',
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: subject,
                  readOnly: locked,
                  decoration: const InputDecoration(labelText: 'Subject'),
                  onChanged: (_) => setState(() {}),
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: body,
                  readOnly: locked,
                  minLines: 4,
                  maxLines: 10,
                  decoration: const InputDecoration(labelText: 'Message body'),
                  onChanged: (_) => setState(() {}),
                ),
                const SizedBox(height: 12),
                Text(switch (confirm) {
                  'discard' =>
                    'Discard this saved message? This cannot be undone.',
                  'markSent' =>
                    'Record contact today and remove this draft? Only do this if you already sent the message elsewhere.',
                  'close' =>
                    pending == null
                        ? 'Close without saving your edits?'
                        : 'Close without confirmation? Reopen the message to check what was saved.',
                  _ =>
                    widget.writable
                        ? 'Changes stay in Vitae. No email is sent.'
                        : 'Read-only access.',
                }),
              ],
              if (widget.status &&
                  loaded &&
                  !busy &&
                  !dirty &&
                  pending == null &&
                  confirm == null)
                generationControls(),
              if (error != null)
                Semantics(
                  liveRegion: true,
                  child: Text(
                    error!,
                    style: TextStyle(
                      color: Theme.of(context).colorScheme.error,
                    ),
                  ),
                ),
            ],
          ),
        ),
        actions: [
          if (confirm != null) ...[
            TextButton(
              onPressed: () => setState(() => confirm = null),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () {
                if (confirm == 'close') {
                  Navigator.pop(context);
                } else {
                  submit(confirm!);
                }
              },
              child: Text(switch (confirm) {
                'markSent' => 'Record as sent',
                'discard' => 'Confirm discard',
                _ => 'Close anyway',
              }),
            ),
          ] else ...[
            TextButton(
              onPressed: busy ? null : close,
              child: const Text('Close message'),
            ),
            if (draft == null && error != null)
              TextButton(onPressed: load, child: const Text('Reload')),
            if (pending != null && !busy)
              FilledButton(
                onPressed: () => submit(pending!.change['action'] as String),
                child: const Text('Retry change'),
              ),
            if (draft != null && !locked) ...[
              if (!dirty) ...[
                TextButton(
                  onPressed: () => setState(() => confirm = 'discard'),
                  child: const Text('Discard message'),
                ),
                FilledButton(
                  onPressed: () => setState(() => confirm = 'markSent'),
                  child: const Text('I sent it'),
                ),
              ] else
                FilledButton(
                  onPressed: () => submit('save'),
                  child: const Text('Save message'),
                ),
            ],
          ],
        ],
      ),
    );
  }
}
