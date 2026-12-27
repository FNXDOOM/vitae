import 'package:flutter/material.dart';
import '../data/live_api.dart';
import '../data/reply_receipt_store.dart';

class ApplicationDelivery extends StatefulWidget {
  const ApplicationDelivery({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.application,
    required this.initial,
    required this.current,
    required this.refresh,
    this.canSend = true,
  });
  final LiveApi api;
  final Device device;
  final String profile, application;
  final bool initial;
  final bool canSend;
  final bool Function() current;
  final Future<void> Function() refresh;
  @override
  State<ApplicationDelivery> createState() => _ApplicationDeliveryState();
}

class _ApplicationDeliveryState extends State<ApplicationDelivery> {
  late final store = ReplyReceiptStore(
    widget.device,
    widget.profile,
    widget.application,
    delivery: true,
  );
  Map<String, String> pending = {};
  bool busy = true, locked = false;
  String? notice;
  bool get active => mounted && widget.current();
  @override
  void initState() {
    super.initState();
    restore();
  }

  Future<void> restore() async {
    try {
      final records = await store.read();
      if (active) {
        setState(() {
          pending = records;
          locked = false;
        });
      }
    } catch (_) {
      if (active) {
        setState(() {
          locked = true;
          notice = 'Unlock secure storage before using Gmail.';
        });
      }
    } finally {
      if (active) setState(() => busy = false);
    }
  }

  Future<void> run(String kind) async {
    if (busy || !active || locked) return;
    final scope = widget;
    final receipts = store;
    setState(() {
      busy = true;
      notice = null;
    });
    var handle = pending[kind];
    try {
      if (handle != null) {
        final accepted = await scope.api.replySent(
          scope.device,
          scope.profile,
          scope.application,
          handle,
          delivery: true,
        );
        if (!accepted) throw const LiveError('Unconfirmed');
      } else {
        if (!scope.canSend || pending.isNotEmpty) return;
        final data = await scope.api.delivery(
          scope.device,
          scope.profile,
          scope.application,
          kind,
        );
        if (!mounted || !scope.current() || data == null) return;
        final approved = await showDialog<bool>(
          context: context,
          builder: (ctx) => AlertDialog(
            scrollable: true,
            title: Text(
              scope.initial
                  ? 'Send application?'
                  : 'Send in the existing thread?',
            ),
            content: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  'From: ${data.account}\nTo: ${data.to}\nSubject: ${data.subject}',
                ),
                if (data.attachments.isNotEmpty)
                  Text('PDFs: ${data.attachments.join(', ')}'),
                const Divider(),
                SelectableText(data.body),
                const Divider(),
                const Text(
                  'Gmail will send this immediately. Review expires in five minutes.',
                ),
              ],
            ),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(ctx, false),
                child: const Text('Cancel'),
              ),
              FilledButton(
                onPressed: () => Navigator.pop(ctx, true),
                child: const Text('Send with Gmail'),
              ),
            ],
          ),
        );
        if (approved != true || !active) return;
        handle = data.receipt;
        await receipts.reserve(kind, handle);
        if (!active) {
          await receipts.clear(kind, handle);
          return;
        }
        await scope.api.delivery(
          scope.device,
          scope.profile,
          scope.application,
          kind,
          confirmation: data.confirmation,
        );
      }
      await receipts.clear(kind, handle);
      if (mounted && scope.current()) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Gmail accepted the message.')),
        );
        await scope.refresh();
      }
    } catch (_) {
      if (active) {
        setState(
          () => notice = handle == null
              ? 'No review available. Check the saved draft and Gmail permissions in Vitae.'
              : 'Delivery unconfirmed. Check Gmail Sent before taking further action.',
        );
      }
    } finally {
      if (active) await restore();
    }
  }

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      if (widget.canSend && pending.isEmpty)
        TextButton.icon(
          icon: const Icon(Icons.outgoing_mail),
          label: Text(
            widget.initial
                ? 'Review application email'
                : 'Review saved follow-up',
          ),
          onPressed: busy || locked
              ? null
              : () => run(widget.initial ? 'application' : 'follow-up'),
        ),
      for (final kind in pending.keys)
        TextButton(
          onPressed: busy || locked ? null : () => run(kind),
          child: Text('Check $kind delivery'),
        ),
      if (notice != null) Text(notice!),
    ],
  );
}
