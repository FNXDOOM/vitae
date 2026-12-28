import 'package:flutter/material.dart';

import '../data/live_api.dart';

class ResumeSettingsScreen extends StatefulWidget {
  const ResumeSettingsScreen({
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
  State<ResumeSettingsScreen> createState() => _ResumeSettingsState();
}

class _ResumeSettingsState extends State<ResumeSettingsScreen> {
  ResumeSettings? saved;
  Json edits = {};
  Json? pending;
  String? problem;
  bool busy = false, stale = false;
  bool get editable => widget.writable && !busy && !stale && pending == null;

  @override
  void initState() {
    super.initState();
    load();
  }

  Future<void> load() async {
    if (busy) return;
    setState(() {
      busy = true;
      problem = null;
    });
    try {
      final result = await widget.api.resumeSettings(
        widget.device,
        widget.profile,
      );
      if (!mounted) return;
      setState(() {
        saved = result;
        stale = false;
        // Keep a conflicting draft for comparison, including a changed
        // field whose previously selected theme has since been deleted.
        edits.removeWhere((key, value) => result.values[key] == value);
      });
    } catch (e) {
      if (mounted) {
        setState(() {
          problem = e is LiveError
              ? e.message
              : 'Could not load résumé settings.';
        });
      }
    } finally {
      if (mounted) {
        setState(() {
          busy = false;
        });
      }
    }
  }

  Future<void> save() async {
    if (busy || stale || !widget.writable || edits.isEmpty) return;
    final data = saved!;
    final body =
        pending ??
        {
          'revision': data.revision,
          for (final key in data.values.keys)
            if (edits.containsKey(key)) key: edits[key],
        };
    setState(() {
      busy = true;
      problem = null;
    });
    try {
      await widget.api.saveResumeSettings(widget.device, widget.profile, body);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        if (e is LiveError &&
            [400, 401, 403, 404, 409, 413, 422].contains(e.status)) {
          pending = null;
          stale = true;
          problem = e.status == 409
              ? 'The profile or theme changed. Reload to compare your edits.'
              : e.message;
        } else {
          pending = body;
          problem =
              'Save unconfirmed. Retry the same changes or leave and check the saved settings.';
        }
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      pending = null;
      edits.clear();
      saved = null;
      busy = false;
    });
    await load();
  }

  Future<void> leave() async {
    if (busy) return;
    final close = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(
          pending == null
              ? 'Discard résumé edits?'
              : 'Leave without confirming?',
        ),
        content: pending == null
            ? null
            : const Text(
                'Your changes may have been saved. Check the settings before making another edit.',
              ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Stay'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: Text(pending == null ? 'Discard' : 'Leave'),
          ),
        ],
      ),
    );
    if (mounted && close == true) Navigator.pop(context);
  }

  void change(String key, Object value) {
    if (!editable) return;
    setState(() {
      if (saved!.values[key] == value) {
        edits.remove(key);
      } else {
        edits[key] = value;
      }
    });
  }

  Widget field<T extends Object>(
    String key,
    String label,
    Map<T, String> options,
  ) {
    final original = saved!.values[key] as T;
    final selected = (edits[key] ?? original) as T;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 10),
      child: DropdownButtonFormField<T>(
        key: ValueKey((key, saved!.revision, selected)),
        initialValue: selected,
        isExpanded: true,
        decoration: InputDecoration(
          labelText: label,
          helperText: edits.containsKey(key)
              ? 'Saved: ${options[original] ?? original}'
              : null,
        ),
        items: [
          for (final item in options.entries)
            DropdownMenuItem(
              value: item.key,
              child: Text(item.value, overflow: TextOverflow.ellipsis),
            ),
          if (!options.containsKey(selected))
            DropdownMenuItem(
              value: selected,
              enabled: false,
              child: Text(
                key == 'themeId' ? 'Theme unavailable' : selected.toString(),
              ),
            ),
        ],
        onChanged: editable
            ? (v) {
                if (v != null) change(key, v);
              }
            : null,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final data = saved;
    final limits = {0: 'All', for (var i = 1; i <= 20; i++) i: '$i'};
    final title = Theme.of(context).textTheme.titleMedium;
    final removedTheme =
        edits.containsKey('themeId') &&
        data?.themes.containsKey(edits['themeId']) != true;
    return PopScope<void>(
      canPop: !busy && edits.isEmpty,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && !busy) leave();
      },
      child: Scaffold(
        appBar: AppBar(title: const Text('Résumé settings')),
        body: SafeArea(
          child: ListView(
            padding: const EdgeInsets.all(20),
            children: [
              Text(
                widget.name,
                style: Theme.of(context).textTheme.headlineSmall,
              ),
              if (!widget.writable) const Text('This connection is read-only.'),
              if (busy) const LinearProgressIndicator(),
              if (data != null) ...[
                const SizedBox(height: 20),
                Text('Base résumé', style: title),
                field('themeId', 'Theme', data.themes),
                field('language', 'Heading and date language', {
                  '': 'Default (English)',
                  for (final language in data.languages) language: language,
                }),
                SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Fit to one page'),
                  subtitle: const Text(
                    'Tighten spacing and type if needed. Longer résumés may still span several pages.',
                  ),
                  value: edits['fit'] ?? data.values['fit'],
                  onChanged: editable ? (v) => change('fit', v) : null,
                ),
                const SizedBox(height: 20),
                Text('New tailored résumés', style: title),
                const Text(
                  'Keep the most relevant entries. You can put omitted entries back later. Existing documents stay unchanged.',
                ),
                field('projects', 'Projects', limits),
                field('items', 'Items per custom section', limits),
                if (removedTheme)
                  const Text('Select an available theme before saving.'),
              ],
              if (problem != null)
                Semantics(liveRegion: true, child: Text(problem!)),
              if (!busy && (stale || data == null))
                OutlinedButton(
                  onPressed: load,
                  child: const Text('Reload settings'),
                ),
              if (widget.writable && data != null && !stale)
                FilledButton(
                  onPressed: busy || edits.isEmpty || removedTheme
                      ? null
                      : save,
                  child: Text(
                    pending == null ? 'Save changes' : 'Retry same changes',
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}
