import 'package:flutter/material.dart';

import '../data/live_api.dart';

class DraftAppearanceDialog extends StatefulWidget {
  const DraftAppearanceDialog({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.application,
    required this.writable,
    required this.current,
  });
  final LiveApi api;
  final Device device;
  final String profile, application;
  final bool writable;
  final bool Function() current;

  @override
  State<DraftAppearanceDialog> createState() => _DraftAppearanceDialogState();
}

class _DraftAppearanceDialogState extends State<DraftAppearanceDialog> {
  DraftAppearance? data;
  final edits = <String, String>{};
  Json? pending;
  bool busy = false, conflict = false;
  String? problem;

  @override
  void initState() {
    super.initState();
    load();
  }

  Future<void> load() async {
    if (busy || !widget.current()) return;
    setState(() {
      busy = true;
      problem = null;
    });
    try {
      final result = await widget.api.draftAppearance(
        widget.device,
        widget.profile,
        widget.application,
      );
      if (!mounted || !widget.current()) return;
      data = result;
      edits.removeWhere(
        (key, value) =>
            value == result.values[key] || key != 'themeId' && !result.resume,
      );
      conflict = false;
    } catch (_) {
      problem = 'Could not read the draft. Check the application and reload.';
    } finally {
      if (mounted) {
        setState(() {
          busy = false;
        });
      }
    }
  }

  Future<void> save() async {
    if (busy ||
        !widget.current() ||
        !widget.writable ||
        conflict ||
        edits.isEmpty) {
      return;
    }
    final body =
        pending ??
        <String, dynamic>{
          'revision': data!.revision,
          for (final key in data!.values.keys)
            if (edits.containsKey(key)) key: edits[key],
        };
    setState(() {
      busy = true;
      problem = null;
    });
    try {
      await widget.api.saveDraftAppearance(
        widget.device,
        widget.profile,
        widget.application,
        body,
      );
      if (mounted) Navigator.pop(context, true);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        if (e is LiveError &&
            const {400, 401, 403, 404, 409, 413, 422}.contains(e.status)) {
          conflict = true;
          pending = null;
          problem = e.status == 409
              ? 'The draft changed or an operation is pending. Reload to review your choices.'
              : e.message;
        } else {
          pending = body;
          problem =
              'Save unconfirmed. Retry the same changes or reopen the draft to check.';
        }
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final state = data;
    final current = widget.current();
    final selected = edits['themeId'];
    final missing =
        selected != null &&
        selected.isNotEmpty &&
        state?.themes.containsKey(selected) != true;
    final editable =
        widget.writable && current && !busy && !conflict && pending == null;
    Widget choice(String key, String label, Map<String, String> choices) {
      final original = state!.values[key]!;
      return Padding(
        padding: const EdgeInsets.only(top: 16),
        child: DropdownButtonFormField<String>(
          key: ValueKey((key, state.revision)),
          initialValue: edits[key] ?? original,
          isExpanded: true,
          decoration: InputDecoration(
            labelText: label,
            helperText: edits.containsKey(key)
                ? 'Saved: ${choices[original]}'
                : null,
          ),
          items: [
            for (final option in choices.entries)
              DropdownMenuItem(
                value: option.key,
                child: Text(option.value, overflow: TextOverflow.ellipsis),
              ),
          ],
          onChanged: !editable
              ? null
              : (value) {
                  if (value == null) return;
                  setState(() {
                    if (value == original) {
                      edits.remove(key);
                    } else {
                      edits[key] = value;
                    }
                  });
                },
        ),
      );
    }

    return PopScope(
      canPop: !busy && edits.isEmpty,
      child: AlertDialog(
        title: const Text('Draft appearance'),
        scrollable: true,
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (!current)
              const Text('This draft is no longer open. Close and refresh.')
            else ...[
              if (state != null) ...[
                const Text(
                  'The theme applies to the résumé and cover letter in this draft. The text stays the same.',
                ),
                choice('themeId', 'Document theme', {
                  if (state.values['themeId'] == ':mixed')
                    ':mixed': 'Keep separate themes',
                  '': 'Profile theme',
                  ...state.themes,
                  if (missing) selected: 'Unavailable theme',
                }),
                if (state.resume) ...[
                  choice('layout', 'Résumé layout', const {
                    'DEFAULT': 'Theme default',
                    'THEME': 'Use theme layout',
                    'SINGLE': 'Single column',
                  }),
                  choice('photo', 'Résumé photo', const {
                    'DEFAULT': 'Profile preference',
                    'SHOW': 'Show profile photo',
                    'HIDE': 'Hide photo',
                  }),
                ],
                if (missing)
                  const Text('Choose an available theme before saving.'),
              ],
              if (busy) const LinearProgressIndicator(),
              if (problem != null) Text(problem!),
            ],
          ],
        ),
        actions: [
          TextButton(
            onPressed: busy ? null : () => Navigator.pop(context, false),
            child: Text(
              edits.isEmpty
                  ? 'Close'
                  : pending == null
                  ? 'Discard changes'
                  : 'Close and check later',
            ),
          ),
          if (current && (conflict || state == null))
            TextButton(
              onPressed: busy ? null : load,
              child: const Text('Reload'),
            ),
          if (current && widget.writable && state != null && !conflict)
            FilledButton(
              onPressed: busy || edits.isEmpty || missing ? null : save,
              child: Text(
                pending == null ? 'Save appearance' : 'Retry same changes',
              ),
            ),
        ],
      ),
    );
  }
}
