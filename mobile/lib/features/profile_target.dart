import 'package:flutter/material.dart';

import '../data/live_api.dart';
import 'workplace_form.dart';

typedef _Request = ({Json body, String key});

class ProfileTargetScreen extends StatefulWidget {
  const ProfileTargetScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.name,
    required this.writable,
  });
  final LiveApi api;
  final Device device;
  final String profile, name;
  final bool writable;

  @override
  State<ProfileTargetScreen> createState() => _ProfileTargetState();
}

String _levelLabel(Json? levels) {
  if (levels == null) return 'Choose levels to enable job scoring.';
  final from = profileLevels[levels['from']]!;
  final to = profileLevels[levels['to']]!;
  return from == to ? from : '$from to $to';
}

class _ProfileTargetState extends State<ProfileTargetScreen> {
  ProfileTarget? data;
  _Request? pending;
  Json? draft;
  String? error;
  bool busy = false;
  bool get ready => !busy && error == null && data != null && pending == null;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    if (busy) return;
    setState(() {
      busy = true;
      error = null;
    });
    try {
      final fresh = await widget.api.profileTarget(
        widget.device,
        widget.profile,
      );
      if (!mounted) return;
      setState(() {
        data = fresh;
        pending = null;
        busy = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        error = e is LiveError
            ? e.message
            : 'Could not load job preferences. Reload to try again.';
      });
    }
  }

  Future<void> _send(Json change, {_Request? retry}) async {
    if (!widget.writable ||
        busy ||
        (retry == null ? !ready : !identical(retry.body, pending?.body))) {
      return;
    }
    final request =
        retry ??
        (body: {'revision': data!.revision, ...change}, key: draftKey());
    final seen = request.body['action'] == 'SEEN';
    setState(() {
      busy = true;
      error = null;
    });
    try {
      await widget.api.changeProfileTarget(
        widget.device,
        widget.profile,
        request.body,
        request.key,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        if (!seen) draft = request.body;
        if (e is LiveError && e.status >= 400 && e.status < 500) {
          pending = null;
          error = e.status == 409
              ? 'Preferences changed elsewhere. Reload to compare.'
              : e.message;
        } else {
          pending = request;
          error =
              'Change unconfirmed. Retry the same request or reload to check.';
        }
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      pending = null;
      if (draft?['action'] == request.body['action']) draft = null;
      busy = false;
    });
    // Do not submit workplace edits against the pre-acknowledgement revision.
    await _load();
    if (mounted && ready && seen) {
      if (data!.seen) {
        await _workplace();
      } else {
        setState(
          () =>
              error = 'Could not confirm the reminder change. Reload to check.',
        );
      }
    }
  }

  Future<void> _workplace({bool preview = false}) async {
    if (!preview && !ready) return;
    final state = data!;
    if (!preview && widget.writable && !state.seen) {
      await _send({'action': 'SEEN'});
      return;
    }
    final answers = await Navigator.push<Json>(
      context,
      MaterialPageRoute(
        builder: (_) => WorkplaceForm(
          initial: preview ? draft!['workplace'] as Json : state.workplace,
          writable: widget.writable && !preview,
        ),
      ),
    );
    if (mounted &&
        !preview &&
        answers != null &&
        state.revision == data?.revision) {
      await _send({'action': 'WORKPLACE', 'workplace': answers});
    }
  }

  Future<void> _levels() async {
    if (!ready || !widget.writable) return;
    final state = data!;
    final levels = await showDialog<Json>(
      context: context,
      builder: (_) => _LevelPicker(initial: state.levels),
    );
    if (mounted && levels != null && state.revision == data?.revision) {
      await _send({'action': 'LEVELS', 'levels': levels});
    }
  }

  @override
  Widget build(BuildContext context) {
    final state = data;
    final retry = pending;
    return PopScope<void>(
      canPop: !busy || state == null,
      child: Scaffold(
        appBar: AppBar(
          title: const Text('Job preferences'),
          actions: [
            IconButton(
              tooltip: 'Reload',
              onPressed: busy ? null : _load,
              icon: const Icon(Icons.refresh),
            ),
          ],
        ),
        body: ListView(
          padding: const EdgeInsets.all(16),
          children: [
            Text(widget.name, style: Theme.of(context).textTheme.titleLarge),
            if (!widget.writable) const Text('Read only'),
            if (busy) const LinearProgressIndicator(),
            if (error != null) ...[
              Text(
                error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
              if (retry != null)
                FilledButton(
                  onPressed: busy
                      ? null
                      : () => _send(retry.body, retry: retry),
                  child: const Text('Retry same request'),
                ),
            ],
            if (draft != null) ...[
              const Text(
                'Your last submission (kept until you leave this screen):',
              ),
              if (draft!['levels'] != null)
                SelectableText(_levelLabel(draft!['levels'] as Json))
              else
                TextButton(
                  onPressed: busy ? null : () => _workplace(preview: true),
                  child: const Text('Review submitted workplace'),
                ),
            ],
            if (state != null) ...[
              const SizedBox(height: 16),
              ListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Experience levels'),
                subtitle: Text(_levelLabel(state.levels)),
                trailing: widget.writable
                    ? const Icon(Icons.edit_outlined)
                    : null,
                onTap: widget.writable && ready ? _levels : null,
              ),
              const Divider(),
              ListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Workplace'),
                subtitle: Text(
                  !state.seen && widget.writable
                      ? 'Review where you want to work.'
                      : 'Work modes, locations and relocation',
                ),
                trailing: const Icon(Icons.chevron_right),
                onTap: ready ? _workplace : null,
              ),
            ],
          ],
        ),
      ),
    );
  }
}

class _LevelPicker extends StatefulWidget {
  const _LevelPicker({required this.initial});
  final Json? initial;
  @override
  State<_LevelPicker> createState() => _LevelPickerState();
}

class _LevelPickerState extends State<_LevelPicker> {
  late final levels = <String, dynamic>{...?widget.initial};

  @override
  Widget build(BuildContext context) => AlertDialog(
    scrollable: true,
    title: const Text('Experience levels'),
    content: Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        for (final part in ['from', 'to'])
          DropdownButtonFormField<String>(
            initialValue: levels[part] as String?,
            isExpanded: true,
            decoration: InputDecoration(
              labelText: part == 'from' ? 'From' : 'To',
            ),
            items: [
              for (final e in profileLevels.entries)
                DropdownMenuItem(
                  value: e.key,
                  child: Text(e.value, overflow: TextOverflow.ellipsis),
                ),
            ],
            onChanged: (value) => setState(() => levels[part] = value),
          ),
      ],
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: levels['from'] == null || levels['to'] == null
            ? null
            : () => Navigator.pop(context, levels),
        child: const Text('Save levels'),
      ),
    ],
  );
}
