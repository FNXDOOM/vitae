import 'package:flutter/material.dart';

import '../data/live_api.dart';

class MessageDraftDialog extends StatefulWidget {
  const MessageDraftDialog({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.app,
    required this.writable,
    required this.current,
  });

  final LiveApi api;
  final Device device;
  final String profile, app;
  final bool writable;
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
    } catch (e) {
      if (!current) return;
      error = e is LiveError ? e.message : 'Could not read the saved message.';
    } finally {
      if (current) setState(() => busy = false);
    }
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
      Navigator.pop(context);
    }
  }

  @override
  Widget build(BuildContext context) {
    final draft = message;
    final locked =
        !widget.writable || busy || pending != null || confirm != null;
    return PopScope<String>(
      canPop: !busy && !dirty && pending == null && confirm == null,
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
