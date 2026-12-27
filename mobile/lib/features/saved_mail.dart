import 'package:flutter/material.dart';
import '../data/demo_data.dart';
import '../data/live_api.dart';

class SavedMail extends StatefulWidget {
  const SavedMail({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.applications,
    this.canMove = false,
  });
  final LiveApi api;
  final Device device;
  final String profile;
  final List<ApplicationItem> applications;
  final bool canMove;
  @override
  State<SavedMail> createState() => _SavedMailState();
}

class _SavedMailState extends State<SavedMail> {
  bool shared = false, busy = true;
  List<Json> messages = [];
  String? next, error;
  final pages = <String?>[null];
  Json? selected;
  ApplicationItem? target;
  Future<void> Function()? retry;

  @override
  void initState() {
    super.initState();
    load();
  }

  Future<void> load() async {
    setState(() {
      busy = true;
      error = null;
      retry = null;
      selected = null;
      target = null;
      messages = [];
      next = null;
    });
    try {
      final result = await widget.api.savedMail(
        widget.device,
        widget.profile,
        shared,
        pages.last,
      );
      if (!mounted) return;
      setState(() {
        messages = result.items;
        next = result.next;
        busy = false;
      });
    } catch (_) {
      if (mounted) {
        setState(() {
          error = 'Could not load saved mail. Check your access and reload.';
          busy = false;
        });
      }
    }
  }

  Future<void> change(
    String action,
    String prompt, {
    ApplicationItem? destination,
  }) async {
    final message = selected!;
    final app = action == 'DISMISS' ? null : destination ?? target;
    final approved = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: const Text('Update saved mail?'),
        content: Text(prompt),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Confirm'),
          ),
        ],
      ),
    );
    if (!mounted || approved != true || busy) return;
    final api = widget.api, device = widget.device, profile = widget.profile;
    final key = draftKey();
    final source = action == 'MOVE' ? target : null;
    await submit(
      () => api.manageMail(
        device,
        profile,
        message,
        action,
        app,
        key,
        source: source,
      ),
    );
  }

  Future<void> submit(Future<void> Function() request) async {
    if (busy) return;
    setState(() {
      busy = true;
      retry = null;
    });
    try {
      await request();
      if (mounted) await load();
    } catch (e) {
      if (mounted) {
        setState(() {
          busy = false;
          selected = null;
          messages = [];
          next = null;
          if (e is LiveError && [400, 401, 403, 404, 409].contains(e.status)) {
            error = e.status == 409
                ? 'Message or application changed. Reload before editing.'
                : 'Update rejected. Reload to check your access.';
          } else {
            retry = request;
            error =
                'Update unconfirmed. Retry the same update or reload to check the saved message.';
          }
        });
      }
    }
  }

  String label(ApplicationItem app) => '${app.company} · ${app.role}';
  String subject(Json row) =>
      row['subject'] == '' ? '(No subject)' : row['subject'] as String;
  @override
  Widget build(BuildContext context) {
    final row = selected;
    final apps = {for (final app in widget.applications) app.id: app};
    return PopScope(
      canPop: !busy,
      child: Scaffold(
        appBar: AppBar(
          title: const Text('Saved mail'),
          leading: IconButton(
            icon: const Icon(Icons.arrow_back),
            tooltip: 'Back',
            onPressed: busy
                ? null
                : () {
                    if (selected == null) {
                      Navigator.pop(context);
                    } else {
                      setState(() {
                        selected = null;
                        target = null;
                      });
                    }
                  },
          ),
        ),
        body: SafeArea(
          child: ListView(
            padding: const EdgeInsets.all(20),
            children: [
              if (busy)
                const LinearProgressIndicator()
              else if (error != null) ...[
                Text(error!),
                if (retry case final request?)
                  FilledButton(
                    onPressed: () => submit(request),
                    child: const Text('Retry update'),
                  ),
                TextButton(onPressed: load, child: const Text('Reload')),
              ] else if (row == null) ...[
                SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Unlinked mail'),
                  subtitle: Text(
                    shared
                        ? 'Shared across all profiles'
                        : 'Linked to this profile',
                  ),
                  value: shared,
                  onChanged: (value) {
                    shared = value;
                    pages
                      ..clear()
                      ..add(null);
                    load();
                  },
                ),
                if (messages.isEmpty) const Text('No saved messages here.'),
                for (final message in messages)
                  ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: Icon(
                      message['handled'] == true
                          ? Icons.mark_email_read_outlined
                          : Icons.mail_outline,
                    ),
                    title: Text(
                      subject(message),
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                    ),
                    subtitle: Text(
                      '${message['from']}\n${DateTime.parse(message['sentAt']).toLocal()}',
                    ),
                    onTap: () => setState(() {
                      selected = message;
                      target = apps[message['applicationId']];
                    }),
                  ),
                Wrap(
                  alignment: WrapAlignment.spaceBetween,
                  children: [
                    if (pages.length > 1)
                      TextButton(
                        onPressed: () {
                          pages.removeLast();
                          load();
                        },
                        child: const Text('Previous'),
                      ),
                    if (next != null)
                      TextButton(
                        onPressed: () {
                          pages.add(next);
                          load();
                        },
                        child: const Text('Next'),
                      ),
                  ],
                ),
              ] else ...[
                Text(
                  subject(row),
                  style: Theme.of(context).textTheme.titleLarge,
                ),
                const SizedBox(height: 8),
                SelectableText(row['from']),
                const Divider(height: 32),
                SelectableText(row['body']),
                const Divider(height: 32),
                if (shared) ...[
                  DropdownButtonFormField<ApplicationItem>(
                    isExpanded: true,
                    decoration: const InputDecoration(labelText: 'Application'),
                    items: [
                      for (final app in widget.applications)
                        DropdownMenuItem(
                          value: app,
                          child: Text(
                            label(app),
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                    ],
                    onChanged: (app) => setState(() => target = app),
                  ),
                  FilledButton(
                    onPressed: target?.revision == null
                        ? null
                        : () => change(
                            'LINK',
                            'Link all visible messages in this thread to ${label(target!)}?',
                          ),
                    child: const Text('Link thread'),
                  ),
                  TextButton(
                    onPressed: () => change(
                      'DISMISS',
                      'Permanently remove this message’s content from Vitae? Gmail keeps the original.',
                    ),
                    child: const Text('Not job-related'),
                  ),
                ] else if (target?.revision != null) ...[
                  Text(label(target!)),
                  if (widget.canMove &&
                      apps.values.any(
                        (a) => a.id != target!.id && a.revision != null,
                      ))
                    TextButton(
                      onPressed: () async {
                        final choice = await showDialog<ApplicationItem>(
                          context: context,
                          builder: (c) => SimpleDialog(
                            title: const Text('Move thread to'),
                            children: [
                              for (final app in apps.values)
                                if (app.id != target!.id &&
                                    app.revision != null)
                                  SimpleDialogOption(
                                    onPressed: () => Navigator.pop(c, app),
                                    child: Text(label(app)),
                                  ),
                            ],
                          ),
                        );
                        if (!mounted || choice == null) return;
                        await change(
                          'MOVE',
                          'Move all visible messages from ${label(target!)} to ${label(choice)}?',
                          destination: choice,
                        );
                      },
                      child: const Text('Move thread'),
                    ),
                  if (row['handled'] == true)
                    FilledButton(
                      onPressed: () => change(
                        'REOPEN',
                        'Return this message to Reply Desk?',
                      ),
                      child: const Text('Reopen'),
                    )
                  else
                    FilledButton(
                      onPressed: () => change(
                        'HANDLE',
                        'Mark this message as handled without sending a reply?',
                      ),
                      child: const Text('No reply needed'),
                    ),
                  TextButton(
                    onPressed: () => change(
                      'UNLINK',
                      'Move the entire thread to unlinked mail, shared across all profiles?',
                    ),
                    child: const Text('Unlink thread'),
                  ),
                ] else
                  const Text(
                    'Close and refresh your applications to manage this message.',
                  ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
