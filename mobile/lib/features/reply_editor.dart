import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import '../data/live_api.dart';
import '../data/reply_receipt_store.dart';

class ReplyEditorButton extends StatefulWidget {
  const ReplyEditorButton({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.application,
    required this.current,
    this.canSend = false,
    this.canCheck = false,
    this.canDraft = true,
  });

  final LiveApi api;
  final Device device;
  final String profile, application;
  final bool Function() current;
  final bool canSend;
  final bool canCheck, canDraft;
  ReplyReceiptStore get receipts =>
      ReplyReceiptStore(device, profile, application);

  @override
  State<ReplyEditorButton> createState() => _ReplyEditorButtonState();
}

class _ReplyEditorButtonState extends State<ReplyEditorButton> {
  bool loading = false;
  Map<String, String> receipts = {};
  int generation = 0;
  String? notice;

  @override
  void initState() {
    super.initState();
    restore();
  }

  @override
  void didUpdateWidget(ReplyEditorButton oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.receipts.key != widget.receipts.key ||
        oldWidget.canSend != widget.canSend ||
        oldWidget.canCheck != widget.canCheck ||
        oldWidget.canDraft != widget.canDraft ||
        oldWidget.api != widget.api) {
      loading = false;
      notice = null;
      receipts = {};
      restore();
    }
  }

  Future<void> restore() async {
    final version = ++generation;
    if (!widget.canSend && !widget.canCheck) return;
    try {
      final saved = await widget.receipts.read();
      if (mounted && generation == version) setState(() => receipts = saved);
    } catch (_) {
      if (mounted && generation == version) {
        setState(
          () => notice = 'Unlock secure storage to check pending replies.',
        );
      }
    }
  }

  Future<void> check(String emailId, String receipt) async {
    final scope = widget;
    if (loading || !scope.current() || !(scope.canSend || scope.canCheck)) {
      return;
    }
    final version = ++generation;
    setState(() => loading = true);
    var confirmed = false;
    try {
      confirmed = await scope.api.replySent(
        scope.device,
        scope.profile,
        scope.application,
        receipt,
      );
      if (confirmed) await scope.receipts.clear(emailId, receipt);
    } catch (_) {
      // An unavailable lookup cannot authorize another send.
    } finally {
      if (mounted && version == generation) {
        setState(() {
          loading = false;
          if (scope.current()) {
            notice = confirmed
                ? 'Gmail accepted this reply.'
                : 'Delivery unconfirmed. Check Gmail Sent before taking further action.';
          }
        });
        await restore();
      }
    }
  }

  Future<void> open() async {
    final scope = widget;
    if (loading || !scope.current() || !scope.canDraft) return;
    final version = ++generation;
    setState(() => loading = true);
    try {
      final draft = await scope.api.openReply(
        scope.device,
        scope.profile,
        scope.application,
      );
      if (!mounted || !scope.current()) return;
      if (draft == null) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text('No unanswered messages for this application.'),
          ),
        );
        return;
      }
      String? sendBlocked;
      if (scope.canSend) {
        try {
          if ((await scope.receipts.read()).containsKey(draft.emailId)) {
            sendBlocked =
                'An earlier reply is unconfirmed. Close this draft and select Check reply status.';
          }
        } catch (_) {
          sendBlocked =
              'Secure storage is unavailable. You can still save this draft.';
        }
      }
      if (!mounted || !scope.current() || version != generation) return;
      final saved = await showDialog<bool>(
        context: context,
        barrierDismissible: false,
        builder: (_) =>
            _Editor(draft: draft, scope: scope, sendBlocked: sendBlocked),
      );
      if (mounted && scope.current() && saved == true) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text(
              scope.canSend
                  ? 'Reply saved in Vitae. Review it in Conversation before sending.'
                  : 'Reply saved in Vitae. No email was sent.',
            ),
          ),
        );
      }
    } catch (_) {
      if (mounted && scope.current()) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text(
              'Could not open this reply. Refresh the application.',
            ),
          ),
        );
      }
    } finally {
      if (mounted && generation == version) {
        setState(() {
          loading = false;
          notice = null;
        });
        await restore();
      }
    }
  }

  @override
  Widget build(BuildContext context) => Wrap(
    children: [
      if (widget.canDraft)
        TextButton.icon(
          onPressed: loading ? null : open,
          icon: const Icon(Icons.reply),
          label: Text(loading ? 'Opening reply…' : 'Draft latest reply'),
        ),
      for (final entry in receipts.entries)
        TextButton.icon(
          onPressed: loading ? null : () => check(entry.key, entry.value),
          icon: const Icon(Icons.mark_email_read_outlined),
          label: Text(
            receipts.length == 1
                ? 'Check reply status'
                : 'Check reply status · ${entry.value.substring(0, 8)}',
          ),
        ),
      if (notice != null) Text(notice!),
    ],
  );
}

class _Editor extends StatefulWidget {
  const _Editor({
    required this.draft,
    required this.scope,
    required this.sendBlocked,
  });
  final String? sendBlocked;
  final ReplyDraft draft;
  final ReplyEditorButton scope;
  @override
  State<_Editor> createState() => _EditorState();
}

class _EditorState extends State<_Editor> {
  late String body = widget.draft.body;
  bool saving = false;
  String? error;
  String? pending;
  bool sent = false;
  String? copyNotice;
  bool get dirty => body != widget.draft.body;

  Future<void> copyReply() async {
    final text = body;
    if (saving || text.trim().isEmpty || !widget.scope.current()) return;
    String notice;
    try {
      await Clipboard.setData(ClipboardData(text: text));
      notice = 'Reply copied.';
    } catch (_) {
      notice = 'Could not copy. Select the text and copy it manually.';
    }
    if (mounted && body == text) setState(() => copyNotice = notice);
  }

  Future<void> reviewAndSend() async {
    final scope = widget.scope;
    if (saving ||
        dirty ||
        sent ||
        widget.sendBlocked != null ||
        !scope.canSend ||
        !scope.current()) {
      return;
    }
    final checking = pending != null;
    bool rejected = false;
    setState(() => saving = true);
    try {
      if (pending != null) {
        final confirmed = await scope.api.replySent(
          scope.device,
          scope.profile,
          scope.application,
          pending!,
        );
        if (!mounted || !scope.current()) return;
        sent = confirmed;
      } else {
        final review = await scope.api.reviewReply(
          scope.device,
          scope.profile,
          scope.application,
          widget.draft,
        );
        if (!mounted || !scope.current() || review == null) return;
        final approved = await showDialog<bool>(
          context: context,
          builder: (ctx) => AlertDialog(
            scrollable: true,
            title: const Text('Send this Gmail reply?'),
            content: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('From: ${review.account}'),
                Text('To: ${review.to}'),
                const Divider(),
                Text(
                  review.subject,
                  style: Theme.of(ctx).textTheme.titleMedium,
                ),
                const SizedBox(height: 12),
                Text(review.body),
              ],
            ),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(ctx, false),
                child: const Text('Cancel'),
              ),
              FilledButton(
                onPressed: () => Navigator.pop(ctx, true),
                child: const Text('Send reply'),
              ),
            ],
          ),
        );
        if (!mounted || approved != true || !scope.current()) return;
        try {
          await scope.receipts.reserve(widget.draft.emailId, review.receipt);
        } catch (_) {
          error =
              'Could not save the receipt. Nothing was sent from this screen. Check pending replies and secure storage.';
          return;
        }
        if (!mounted || !scope.current()) {
          await scope.receipts.clear(widget.draft.emailId, review.receipt);
          return;
        }
        setState(() => pending = review.receipt);
        await scope.api.reviewReply(
          scope.device,
          scope.profile,
          scope.application,
          widget.draft,
          approved: review,
        );
        if (!mounted || !scope.current()) return;
        sent = true;
      }
    } catch (e) {
      if (!mounted) return;
      if (pending == null) {
        error = e is LiveError && e.status == 403
            ? 'Check Gmail permissions in Vitae settings.'
            : 'Could not review this draft. Check Gmail Sent and reopen the latest reply.';
      } else if (!checking && e is LiveError && e.status == 409) {
        rejected = true;
        error =
            'This review is no longer valid. Check Gmail Sent and reopen the latest reply.';
      }
    } finally {
      if (sent || rejected) {
        try {
          await scope.receipts.clear(widget.draft.emailId, pending!);
        } catch (_) {
          // A retained handle can safely be checked again.
        }
      }
      if (mounted) {
        setState(() {
          saving = false;
          if (!scope.current()) {
            error =
                'The application changed. Close this reply and check Gmail Sent.';
          }
        });
      }
    }
  }

  Future<void> close() async {
    if (saving) return;
    if (dirty) {
      final discard = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: const Text('Discard local changes?'),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Keep editing'),
            ),
            TextButton(
              onPressed: () => Navigator.pop(context, true),
              child: const Text('Discard'),
            ),
          ],
        ),
      );
      if (!mounted || discard != true) return;
    }
    Navigator.pop(context, false);
  }

  Future<void> save() async {
    final scope = widget.scope;
    if (saving || !dirty || error != null) return;
    if (!scope.current()) {
      setState(
        () => error =
            'The application changed. Copy your text and reopen the reply.',
      );
      return;
    }
    setState(() => saving = true);
    try {
      await scope.api.saveReply(
        scope.device,
        scope.profile,
        scope.application,
        widget.draft,
        body,
      );
      if (mounted) Navigator.pop(context, true);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        saving = false;
        error = e is LiveError && e.status == 409
            ? 'This reply changed. Copy your text and reopen the latest reply.'
            : 'Save unconfirmed. Copy your text and reopen the reply to check.';
      });
    }
  }

  @override
  Widget build(BuildContext context) => PopScope<bool>(
    canPop: !dirty && !saving,
    onPopInvokedWithResult: (didPop, _) {
      if (!didPop) close();
    },
    child: AlertDialog(
      scrollable: true,
      title: Text(
        sent
            ? 'Reply sent'
            : pending != null
            ? 'Gmail delivery'
            : 'Reply draft',
      ),
      content: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(widget.draft.from),
          Text(widget.draft.subject),
          const SizedBox(height: 12),
          TextFormField(
            initialValue: widget.draft.body,
            minLines: 4,
            maxLines: 10,
            maxLength: 20000,
            decoration: const InputDecoration(labelText: 'Your reply'),
            readOnly: saving || error != null || pending != null,
            onChanged: (value) => setState(() {
              body = value;
              copyNotice = null;
            }),
          ),
          if (copyNotice != null)
            Semantics(liveRegion: true, child: Text(copyNotice!)),
          Text(
            error ??
                widget.sendBlocked ??
                (sent
                    ? 'Gmail accepted your reply.'
                    : pending != null
                    ? (saving
                          ? 'Checking Gmail delivery…'
                          : 'Delivery unconfirmed. Check Gmail Sent before taking further action. Checking status won’t send another email.')
                    : 'Saving keeps this draft in Vitae. It won’t send an email.'),
          ),
        ],
      ),
      actions: [
        TextButton(
          onPressed: saving ? null : close,
          child: const Text('Close'),
        ),
        TextButton(
          onPressed: saving || body.trim().isEmpty ? null : copyReply,
          child: const Text('Copy reply'),
        ),
        if (widget.scope.canSend &&
            widget.sendBlocked == null &&
            !dirty &&
            !sent &&
            error == null &&
            body.trim().isNotEmpty)
          FilledButton(
            onPressed: saving ? null : reviewAndSend,
            child: Text(pending == null ? 'Review and send' : 'Check status'),
          ),
        if (pending == null)
          FilledButton(
            onPressed: !dirty || saving || error != null || body.length > 20000
                ? null
                : save,
            child: Text(saving ? 'Saving…' : 'Save draft'),
          ),
      ],
    ),
  );
}
