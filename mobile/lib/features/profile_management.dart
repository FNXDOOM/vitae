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
      if (!mounted) return;
      setState(() => view = fresh);
      if (widget.translation || widget.translationStatus) {
        await _restoreTranslation();
      }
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
    final request = await widget.device.translationRequest(widget.profile);
    if (!mounted) return;
    if (request != null) {
      setState(() {
        pending = request;
        error =
            'Translation unconfirmed. Check your profiles or retry the same request when writing is available.';
      });
      return;
    }
    final saved = await widget.device.pendingProfileTranslation(widget.profile);
    if (!mounted || saved == null) return;
    setState(() {
      progress = (profileId: saved.copy, status: 'UNKNOWN');
      language = saved.language;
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
      if (status.status == 'DONE' || status.status == 'FAILED') {
        await widget.device.clearPendingTranslation(widget.profile);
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
        (action == 'TRANSLATE' && !_canTranslate)) {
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

  bool get _canTranslate =>
      widget.translation &&
      (progress == null ||
          progress!.status == 'DONE' ||
          progress!.status == 'FAILED');

  Future<void> _send(_Change change) async {
    if (busy || !widget.writable || (pending != null && pending != change)) {
      return;
    }
    final translating = change.body['action'] == 'TRANSLATE';
    if (translating && !_canTranslate) return;
    final retrying = pending != null;
    setState(() {
      busy = true;
      error = null;
    });
    try {
      if (translating) {
        await widget.device.saveTranslationRequest(
          widget.profile,
          change.body,
          change.key,
        );
        if (!mounted) return;
        final result = await widget.api.translateProfile(
          widget.device,
          widget.profile,
          change.body,
          change.key,
        );
        final entered = change.body['language'];
        language = entered is String ? entered : '';
        if (result.status == 'DONE' || result.status == 'FAILED') {
          await widget.device.clearPendingTranslation(widget.profile);
        } else {
          await widget.device.rememberPendingTranslation((
            source: widget.profile,
            copy: result.profileId,
            language: language,
          ));
        }
        if (mounted) {
          setState(() {
            busy = false;
            pending = null;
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
      var rejected =
          e is LiveError &&
          e.status >= 400 &&
          e.status < 500 &&
          e.status != 408 &&
          (!translating || !retrying);
      if (translating && rejected) {
        try {
          await widget.device.clearPendingTranslation(widget.profile);
        } catch (_) {
          rejected = false;
        }
      }
      if (!mounted) return;
      setState(() {
        busy = false;
        if (rejected && e is LiveError) {
          view = null;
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
                    onPressed:
                        busy ||
                            !widget.writable ||
                            (retry.body['action'] == 'TRANSLATE' &&
                                !widget.translation)
                        ? null
                        : () => _send(retry),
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
                else if (pending == null) ...[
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
                      onTap: busy || !_canTranslate
                          ? null
                          : () => _edit('TRANSLATE'),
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
