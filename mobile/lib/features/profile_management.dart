import 'package:flutter/material.dart';

import '../data/live_api.dart';
import 'profile_dialog.dart';
import 'profile_translation_tile.dart';

typedef _Change = ({Json body, String key});

class ProfileManagementScreen extends StatefulWidget {
  const ProfileManagementScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.writable,
    required this.deletion,
    this.translation = false,
    this.translationStatus = false,
  });

  final LiveApi api;
  final Device device;
  final String profile;
  final bool writable, deletion, translation, translationStatus;

  @override
  State<ProfileManagementScreen> createState() => _ProfileManagementState();
}

class _ProfileManagementState extends State<ProfileManagementScreen> {
  ProfileManagement? view;
  _Change? pending;
  String? error;
  bool busy = false;
  TranslationOutcome? progress;
  String language = '';

  @override
  void initState() {
    super.initState();
    _load();
    _restoreTranslation();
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

  Future<void> _restoreTranslation() async {
    final pending = await widget.device.pendingProfileTranslation();
    if (!mounted || pending == null || pending.source != widget.profile) return;
    setState(() {
      progress = (profileId: pending.copy, status: 'UNKNOWN');
      language = pending.language;
    });
  }

  Future<void> _checkTranslation() async {
    final current = progress;
    if (busy ||
        current == null ||
        (!widget.translation && !widget.translationStatus)) {
      return;
    }
    setState(() {
      busy = true;
      error = null;
    });
    try {
      final status = await widget.api.profileTranslationStatus(
        widget.device,
        widget.profile,
        current.profileId,
      );
      if (status.status == 'DONE') {
        await widget.device.clearPendingTranslation();
      }
      if (mounted) setState(() => progress = status);
    } catch (e) {
      if (mounted) {
        setState(
          () => error =
              'Could not check this translation. It may still be pending. Review the copied profile before making another request.',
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
        (action == 'DELETE' && (!current.canDelete || !widget.deletion)) ||
        (action == 'TRANSLATE' && !widget.translation)) {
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
      if (change.body['action'] == 'TRANSLATE') {
        final result = await widget.api.translateProfile(
          widget.device,
          widget.profile,
          change.body,
          change.key,
        );
        final entered = change.body['language'];
        language = entered is String ? entered : '';
        await widget.device.rememberPendingTranslation((
          source: widget.profile,
          copy: result.profileId,
          language: language,
        ));
        if (mounted) {
          setState(() {
            busy = false;
            progress = result;
          });
        }
        return;
      }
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
                if (progress != null)
                  PendingProfileTranslationTile(
                    language: language,
                    status: progress!.status,
                    busy: busy,
                    onCheck: _checkTranslation,
                    onContinue: () {
                      if (mounted) {
                        Navigator.of(context).pop(progress!.profileId);
                      }
                    },
                  ),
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
                  if (widget.translation)
                    ListTile(
                      leading: const Icon(Icons.translate),
                      title: const Text('Translate profile'),
                      subtitle: const Text(
                        'Create a copy in another language and review the result.',
                      ),
                      onTap: busy ? null : () => _edit('TRANSLATE'),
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
