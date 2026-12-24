import 'package:flutter/material.dart';

import '../data/demo_data.dart';
import '../design/tokens.dart';
import '../design/widgets.dart';
import 'application_sheets.dart';

class ReplyDeskScreen extends StatefulWidget {
  const ReplyDeskScreen({
    super.key,
    required this.repository,
    required this.onOpenSettings,
  });

  final DemoRepository repository;
  final VoidCallback onOpenSettings;

  @override
  State<ReplyDeskScreen> createState() => _ReplyDeskScreenState();
}

class _ReplyDeskScreenState extends State<ReplyDeskScreen> {
  String? _selectedId;

  MailThread? get _selected {
    final id = _selectedId;
    if (id == null) return null;
    return widget.repository.threadById(id);
  }

  void _openThread(String id) {
    widget.repository.markThreadRead(id);
    setState(() => _selectedId = id);
  }

  void _compose(MailThread thread) {
    showDossierSheet<void>(
      context,
      _ComposerSheet(repository: widget.repository, threadId: thread.id),
    );
  }

  Widget _mailCard(MailThread thread, int index) {
    final palette = DossierScope.of(context).palette;
    return Entrance(
      index: index,
      child: Padding(
        padding: const EdgeInsets.only(bottom: 13),
        child: Pressable(
          onTap: () => _openThread(thread.id),
          semanticLabel: 'Open message from ${thread.sender}',
          color: palette.card,
          border: Border.all(
            color: thread.unread
                ? palette.stageColor(thread.stage).withValues(alpha: 0.45)
                : palette.lineCard,
          ),
          borderRadius: 12,
          padding: const EdgeInsets.all(16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: <Widget>[
              Container(
                height: 4,
                margin: const EdgeInsets.only(bottom: 14),
                decoration: BoxDecoration(
                  borderRadius: BorderRadius.circular(4),
                  gradient: LinearGradient(
                    colors: <Color>[
                      palette.stageColor(DossierStage.sent),
                      palette.stageColor(DossierStage.rejected),
                      palette.stageColor(DossierStage.sent),
                    ],
                  ),
                ),
              ),
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: <Widget>[
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: <Widget>[
                        Text(
                          thread.company,
                          style: Theme.of(context).textTheme.titleSmall,
                        ),
                        const SizedBox(height: 3),
                        Text(
                          '${thread.sender} · ${thread.timeLabel}',
                          style: Theme.of(context).textTheme.bodySmall,
                        ),
                      ],
                    ),
                  ),
                  TweenAnimationBuilder<double>(
                    tween: Tween<double>(begin: 1.35, end: 1),
                    duration: dossierDuration(
                      context,
                      const Duration(milliseconds: 420),
                    ),
                    curve: Curves.easeOutBack,
                    builder: (context, value, child) => Transform.scale(
                      scale: value,
                      child: Transform.rotate(angle: -0.18, child: child),
                    ),
                    child: Container(
                      width: 44,
                      height: 44,
                      decoration: BoxDecoration(
                        shape: BoxShape.circle,
                        border: Border.all(
                          color: palette.muted,
                          style: BorderStyle.solid,
                        ),
                      ),
                      child: Icon(
                        Icons.mail_outline,
                        size: 20,
                        color: palette.muted,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 14),
              Text(
                thread.subject,
                style: Theme.of(context).textTheme.headlineSmall,
              ),
              const SizedBox(height: 8),
              Text(
                thread.preview,
                style: Theme.of(context).textTheme.bodyMedium?.copyWith(
                  color: palette.document,
                  height: 1.5,
                ),
                maxLines: 3,
                overflow: TextOverflow.ellipsis,
              ),
              const SizedBox(height: 12),
              Row(
                children: <Widget>[
                  StageBadge(thread.stage),
                  const Spacer(),
                  Text(
                    thread.unread ? 'New' : 'Open letter',
                    style: Theme.of(context).textTheme.labelMedium?.copyWith(
                      color: thread.unread ? palette.danger : palette.muted,
                    ),
                  ),
                  const SizedBox(width: 5),
                  Icon(Icons.arrow_forward, size: 15, color: palette.muted),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _reader(MailThread thread) {
    final palette = DossierScope.of(context).palette;
    final application = thread.applicationId.isEmpty
        ? null
        : widget.repository.applicationById(thread.applicationId);
    return ListView(
      padding: const EdgeInsets.fromLTRB(20, 8, 20, 28),
      children: <Widget>[
        Entrance(
          child: Row(
            children: <Widget>[
              IconButton(
                onPressed: () => setState(() => _selectedId = null),
                icon: const Icon(Icons.arrow_back),
                tooltip: 'Back to inbox',
              ),
              Expanded(
                child: Text(
                  'Reply desk',
                  style: Theme.of(context).textTheme.titleMedium,
                ),
              ),
              const DemoBanner(compact: true),
            ],
          ),
        ),
        const SizedBox(height: 10),
        Entrance(
          index: 1,
          child: PaperCard(
            raised: true,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: <Widget>[
                InkArtwork(
                  kind: InkArtKind.letter,
                  height: 100,
                  semanticLabel: 'An envelope drawn in ink',
                ),
                Text(
                  thread.subject,
                  style: Theme.of(context).textTheme.headlineMedium,
                ),
                const SizedBox(height: 8),
                Text(
                  '${thread.sender} · ${thread.company}',
                  style: Theme.of(context).textTheme.titleSmall,
                ),
                Text(
                  thread.timeLabel,
                  style: Theme.of(context).textTheme.bodySmall,
                ),
                const Divider(height: 26),
                Text(
                  thread.body,
                  style: Theme.of(context).textTheme.bodyLarge?.copyWith(
                    fontFamily: DossierScope.of(context).settings.headingFont,
                    height: 1.65,
                    color: palette.document,
                  ),
                ),
              ],
            ),
          ),
        ),
        const SizedBox(height: 14),
        if (application != null)
          secondaryButton(
            context,
            'Linked application · ${application.company}',
            () => showApplicationDetail(
              context,
              widget.repository,
              application.id,
            ),
            icon: Icons.link_outlined,
          ),
        const SizedBox(height: 12),
        if (thread.draft.isNotEmpty)
          PaperCard(
            color: palette.stageTint(DossierStage.draft),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: <Widget>[
                Text(
                  'Saved draft',
                  style: Theme.of(context).textTheme.titleSmall,
                ),
                const SizedBox(height: 8),
                Text(
                  thread.draft,
                  maxLines: 5,
                  overflow: TextOverflow.ellipsis,
                ),
                const SizedBox(height: 10),
                TextButton(
                  onPressed: () => _compose(thread),
                  child: const Text('Edit draft'),
                ),
              ],
            ),
          ),
        if (thread.demoConfirmed)
          Padding(
            padding: const EdgeInsets.only(bottom: 12),
            child: Text(
              'Demo confirmation recorded · no email was sent',
              style: Theme.of(
                context,
              ).textTheme.bodySmall?.copyWith(color: palette.warning),
            ),
          ),
        const SizedBox(height: 8),
        SizedBox(
          width: double.infinity,
          child: primaryButton(
            context,
            thread.draft.isEmpty ? 'Draft reply' : 'Continue draft',
            () => _compose(thread),
            icon: Icons.edit_outlined,
          ),
        ),
        const SizedBox(height: 10),
        Center(
          child: Text(
            'Opening or saving a draft never sends mail.',
            style: Theme.of(context).textTheme.bodySmall,
          ),
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    final selected = _selected;
    final threads = widget.repository.threads;
    final unread = threads.where((thread) => thread.unread).length;
    return AnimatedSwitcher(
      duration: dossierDuration(context, const Duration(milliseconds: 300)),
      child: selected != null
          ? _reader(selected)
          : ListView(
              key: const ValueKey('inbox-list'),
              padding: const EdgeInsets.fromLTRB(20, 10, 20, 28),
              children: <Widget>[
                Entrance(
                  child: Row(
                    children: <Widget>[
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: <Widget>[
                            Text(
                              unread == 1
                                  ? '1 message needs a reply'
                                  : '$unread messages need a reply',
                              style: Theme.of(context).textTheme.bodySmall,
                            ),
                            const SizedBox(height: 4),
                            Text(
                              'Inbox',
                              style: Theme.of(context).textTheme.displaySmall,
                            ),
                          ],
                        ),
                      ),
                      const DemoBanner(compact: true),
                    ],
                  ),
                ),
                const SizedBox(height: 16),
                Entrance(
                  index: 1,
                  child: PaperCard(
                    color: palette.warningSurface,
                    borderColor: palette.warning.withValues(alpha: 0.25),
                    child: Row(
                      children: <Widget>[
                        Icon(Icons.cloud_off_outlined, color: palette.warning),
                        const SizedBox(width: 12),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: <Widget>[
                              Text(
                                'Demo inbox',
                                style: Theme.of(context).textTheme.titleSmall,
                              ),
                              Text(
                                'Connect Gmail on the web for live employer replies.',
                                style: Theme.of(context).textTheme.bodySmall,
                              ),
                            ],
                          ),
                        ),
                        TextButton(
                          onPressed: widget.onOpenSettings,
                          child: const Text('Connection'),
                        ),
                      ],
                    ),
                  ),
                ),
                const SizedBox(height: 20),
                ...threads.asMap().entries.map(
                  (entry) => _mailCard(entry.value, entry.key + 2),
                ),
              ],
            ),
    );
  }
}

class _ComposerSheet extends StatefulWidget {
  const _ComposerSheet({required this.repository, required this.threadId});

  final DemoRepository repository;
  final String threadId;

  @override
  State<_ComposerSheet> createState() => _ComposerSheetState();
}

class _ComposerSheetState extends State<_ComposerSheet> {
  late final TextEditingController _controller;

  @override
  void initState() {
    super.initState();
    final thread = widget.repository.threadById(widget.threadId);
    final draft = thread?.draft ?? '';
    _controller = TextEditingController(
      text: draft.isNotEmpty
          ? draft
          : 'Hi ${thread?.sender.split(' ').first ?? 'there'},\n\nThank you for your message. I will be happy to discuss this further.\n\nBest,\nJane',
    );
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  void _save() {
    final messenger = ScaffoldMessenger.of(context);
    widget.repository.saveDraft(widget.threadId, _controller.text);
    Navigator.pop(context);
    messenger.showSnackBar(
      const SnackBar(content: Text('Draft saved · nothing sent')),
    );
  }

  Future<void> _confirmSend() async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: const Text('Confirm demo send'),
        content: const Text(
          'This is demo mode. No email will be sent and no employer will be contacted.',
        ),
        actions: <Widget>[
          TextButton(
            onPressed: () => Navigator.pop(dialogContext, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(dialogContext, true),
            child: const Text('Confirm demo'),
          ),
        ],
      ),
    );
    if (confirmed != true || !mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    widget.repository.confirmDemoSend(widget.threadId);
    Navigator.pop(context);
    messenger.showSnackBar(
      const SnackBar(content: Text('Demo confirmed · no email was sent')),
    );
  }

  @override
  Widget build(BuildContext context) {
    final thread = widget.repository.threadById(widget.threadId);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: <Widget>[
        Row(
          children: <Widget>[
            Expanded(
              child: Text(
                'Reply to ${thread?.sender ?? 'employer'}',
                style: Theme.of(context).textTheme.headlineMedium,
              ),
            ),
            IconButton(
              onPressed: () => Navigator.pop(context),
              icon: const Icon(Icons.close),
              tooltip: 'Close',
            ),
          ],
        ),
        const SizedBox(height: 6),
        Text(
          'To: ${thread?.sender ?? ''} · ${thread?.company ?? ''}',
          style: Theme.of(context).textTheme.bodySmall,
        ),
        const SizedBox(height: 16),
        TextField(
          controller: _controller,
          minLines: 8,
          maxLines: 12,
          decoration: const InputDecoration(
            labelText: 'Message',
            alignLabelWithHint: true,
          ),
        ),
        const SizedBox(height: 12),
        Container(
          padding: const EdgeInsets.all(12),
          decoration: BoxDecoration(
            color: DossierScope.of(context).palette.track,
            borderRadius: BorderRadius.circular(8),
          ),
          child: const Row(
            children: <Widget>[
              Icon(Icons.attach_file, size: 18),
              SizedBox(width: 8),
              Expanded(
                child: Text(
                  'Resume and cover letter are attached only after live server confirmation',
                ),
              ),
            ],
          ),
        ),
        const SizedBox(height: 18),
        Row(
          children: <Widget>[
            Expanded(child: secondaryButton(context, 'Save draft', _save)),
            const SizedBox(width: 10),
            Expanded(
              child: primaryButton(
                context,
                'Review send',
                _confirmSend,
                icon: Icons.send_outlined,
              ),
            ),
          ],
        ),
      ],
    );
  }
}
