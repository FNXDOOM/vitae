import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter/material.dart';

import '../data/demo_data.dart';
import '../data/live_api.dart';
import '../design/widgets.dart';

class DocumentChatScreen extends StatefulWidget {
  const DocumentChatScreen({
    super.key,
    required this.current,
    required this.writable,
    required this.load,
    required this.undo,
  });
  final bool Function() current, writable;
  final Future<DocumentChatPage> Function(String?) load;
  final Future<void> Function(String, DocumentMessage) undo;

  @override
  State<DocumentChatScreen> createState() => _DocumentChatState();
}

class _DocumentChatState extends State<DocumentChatScreen> {
  final cursors = <String?>[null];
  late Future<DocumentChatPage> page = widget.load(null);
  bool saving = false;
  String? error;
  Future<void> Function()? retry;

  void showPage(String? cursor, {bool back = false, bool reload = false}) {
    if (!widget.current() || saving) return;
    setState(() {
      if (back) {
        cursors.removeLast();
      } else if (!reload) {
        cursors.add(cursor);
      }
      page = widget.load(cursors.last);
    });
  }

  Future<void> confirm(DocumentMessage message) async {
    if (saving || !widget.writable() || error != null) return;
    final names = message.documents
        .map(
          (kind) => switch (kind) {
            DocumentKind.resume => 'Resume',
            DocumentKind.coverLetter => 'Cover letter',
            DocumentKind.email => 'Email',
          },
        )
        .join(', ');
    final tone = message.previousTone == null
        ? ''
        : '\nLetter tone: ${message.tone} → ${message.previousTone}';
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: const Text('Undo this reply?'),
        content: Text(
          '$names$tone\n\nThis restores the text changed by this reply and saves a version of each document. Nothing will be sent.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Confirm undo'),
          ),
        ],
      ),
    );
    if (!mounted || ok != true || !widget.writable()) return;
    final key = draftKey();
    await submit(() => widget.undo(key, message));
  }

  Future<void> submit(Future<void> Function() send) async {
    if (saving || !widget.writable()) return;
    setState(() => saving = true);
    try {
      await send();
      if (!mounted) return;
      if (widget.current()) {
        Navigator.pop(context);
      } else {
        setState(() => saving = false);
      }
    } catch (e) {
      if (!mounted) return;
      final status = e is LiveError ? e.status : 0;
      final rejected = const {
        400,
        401,
        403,
        404,
        409,
        413,
        415,
        422,
      }.contains(status);
      setState(() {
        saving = false;
        retry = rejected ? null : send;
        error = rejected
            ? 'This reply can no longer be undone. Go back and check the saved documents.'
            : 'Undo unconfirmed. Retry this request or go back to check the saved documents.';
      });
    }
  }

  Widget messageCard(DocumentMessage m) {
    final who = m.role == 'AI' ? 'Vitae' : 'You';
    return PaperCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            '$who · ${formatLongDate(m.createdAt)} · ${formatClock(m.createdAt)}',
            style: Theme.of(context).textTheme.bodySmall,
          ),
          if (m.target != null) Text('About: ${m.target}'),
          const SizedBox(height: 8),
          // Keep the reply readable in Web semantics before it receives focus.
          if (kIsWeb)
            SelectionArea(child: Text(m.text))
          else
            SelectableText(m.text),
          if (m.undone)
            const Text('Changes undone')
          else if (m.revision != null && widget.writable())
            TextButton.icon(
              icon: const Icon(Icons.undo),
              onPressed: () => confirm(m),
              label: const Text('Undo reply'),
            ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) => PopScope<void>(
    canPop: !saving,
    child: Scaffold(
      appBar: AppBar(title: const Text('Document conversation')),
      body: SafeArea(
        child: FutureBuilder<DocumentChatPage>(
          future: page,
          builder: (context, snapshot) {
            if (!widget.current()) {
              return const Center(
                child: Text('Application changed. Go back to reopen it.'),
              );
            }
            if (saving || snapshot.connectionState == ConnectionState.waiting) {
              return const Center(child: CircularProgressIndicator());
            }
            if (snapshot.hasError || error != null) {
              return ListView(
                padding: const EdgeInsets.all(20),
                children: [
                  Text(error ?? 'Could not load the conversation.'),
                  if (retry != null && widget.writable())
                    TextButton(
                      onPressed: () => submit(retry!),
                      child: const Text('Retry undo'),
                    ),
                  if (error == null)
                    TextButton(
                      onPressed: () => showPage(null, reload: true),
                      child: const Text('Retry'),
                    ),
                ],
              );
            }
            final data = snapshot.requireData;
            return ListView.separated(
              key: ValueKey(cursors.last),
              padding: const EdgeInsets.all(16),
              itemCount: data.items.length + 2,
              separatorBuilder: (_, _) => const SizedBox(height: 12),
              itemBuilder: (context, i) {
                if (i == 0) {
                  if (cursors.length > 1) {
                    return TextButton(
                      onPressed: () => showPage(null, back: true),
                      child: const Text('Newer messages'),
                    );
                  }
                  return Text(
                    data.items.isEmpty
                        ? 'No messages yet.'
                        : 'Latest messages first',
                  );
                }
                if (i <= data.items.length) {
                  return messageCard(data.items[i - 1]);
                }
                if (data.before == null) return const SizedBox.shrink();
                return TextButton(
                  onPressed: () => showPage(data.before),
                  child: const Text('Older messages'),
                );
              },
            );
          },
        ),
      ),
    ),
  );
}
