import 'package:flutter/material.dart';

import '../data/live_api.dart';
import 'profile_dialog.dart';

typedef _Change = ({Json body, String key});

class ProfileManagementScreen extends StatefulWidget {
  const ProfileManagementScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.writable,
    required this.deletion,
  });

  final LiveApi api;
  final Device device;
  final String profile;
  final bool writable, deletion;

  @override
  State<ProfileManagementScreen> createState() => _ProfileManagementState();
}

class _ProfileManagementState extends State<ProfileManagementScreen> {
  ProfileManagement? view;
  _Change? pending;
  String? error;
  bool busy = false;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    if (busy || pending != null) return;
    setState(() {
      busy = true;
      error = null;
      view = null;
    });
    try {
      final fresh = await widget.api.profileManagement(
        widget.device,
        widget.profile,
      );
      if (mounted) setState(() => view = fresh);
    } catch (e) {
      if (mounted) {
        setState(
          () => error = e is LiveError
              ? e.message
              : 'Could not load profile details.',
        );
      }
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  Future<void> _edit(String action) async {
    final current = view;
    if (current == null ||
        busy ||
        !widget.writable ||
        pending != null ||
        (action == 'DELETE' && (!current.canDelete || !widget.deletion))) {
      return;
    }
    final body = await showDialog<Json>(
      context: context,
      builder: (_) => ProfileDialog(
        action: action,
        currentName: current.name,
        applications: current.applications,
        searches: current.searches,
        fallbackName: current.fallbackName,
      ),
    );
    if (!mounted || body == null || view != current) return;
    await _send((
      body: {...body, 'revision': current.revision},
      key: draftKey(),
    ));
  }

  Future<void> _send(_Change change) async {
    if (busy || !widget.writable || (pending != null && pending != change)) {
      return;
    }
    setState(() {
      busy = true;
      error = null;
    });
    try {
      final selected = await widget.api.manageProfile(
        widget.device,
        widget.profile,
        change.body,
        change.key,
      );
      if (mounted) Navigator.of(context).pop(selected);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        view = null;
        if (e is LiveError &&
            e.status >= 400 &&
            e.status < 500 &&
            e.status != 408) {
          pending = null;
          error = e.status == 409
              ? 'The profile changed or is busy. Reload and review it before trying again.'
              : e.message;
        } else {
          pending = change;
          error =
              'Change unconfirmed. Retry the same request or go back to check your profiles.';
        }
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final current = view;
    final retry = pending;
    final colors = Theme.of(context).colorScheme;
    return PopScope<String>(
      canPop: !busy || (current == null && retry == null),
      child: Scaffold(
        appBar: AppBar(title: const Text('Manage profiles')),
        body: SafeArea(
          child: ListView(
            padding: const EdgeInsets.all(20),
            children: [
              if (busy) const LinearProgressIndicator(),
              if (error != null) ...[
                Text(error!, style: TextStyle(color: colors.error)),
                if (retry != null)
                  FilledButton(
                    onPressed: () => _send(retry),
                    child: const Text('Retry same request'),
                  )
                else
                  OutlinedButton(
                    onPressed: _load,
                    child: const Text('Reload profile'),
                  ),
              ],
              if (current != null) ...[
                Text(
                  current.name,
                  style: Theme.of(context).textTheme.headlineSmall,
                ),
                const SizedBox(height: 8),
                Text(
                  'Applications: ${current.applications} · Agent searches: ${current.searches}',
                ),
                const SizedBox(height: 16),
                if (!widget.writable)
                  const Text('This device has read-only access.')
                else ...[
                  ListTile(
                    leading: const Icon(Icons.add),
                    title: const Text('Create profile'),
                    subtitle: const Text(
                      'Start with shared basics, languages and facts.',
                    ),
                    onTap: busy ? null : () => _edit('CREATE'),
                  ),
                  ListTile(
                    leading: const Icon(Icons.copy_outlined),
                    title: const Text('Copy profile'),
                    subtitle: const Text(
                      'Copy sections and settings in the original language.',
                    ),
                    onTap: busy ? null : () => _edit('COPY'),
                  ),
                  ListTile(
                    leading: const Icon(Icons.edit_outlined),
                    title: const Text('Rename profile'),
                    onTap: busy ? null : () => _edit('RENAME'),
                  ),
                  if (widget.deletion) ...[
                    const Divider(),
                    if (current.canDelete)
                      ListTile(
                        textColor: colors.error,
                        iconColor: colors.error,
                        leading: const Icon(Icons.delete_outline),
                        title: const Text('Delete profile'),
                        onTap: busy ? null : () => _edit('DELETE'),
                      )
                    else
                      const Text(
                        'Create another profile before deleting your only profile.',
                      ),
                  ],
                ],
              ],
            ],
          ),
        ),
      ),
    );
  }
}
