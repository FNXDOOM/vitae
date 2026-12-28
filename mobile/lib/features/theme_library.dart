import 'dart:convert';

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';

import '../data/live_api.dart';

class ThemeLibraryScreen extends StatefulWidget {
  const ThemeLibraryScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.name,
    required this.writable,
    required this.current,
  });
  final LiveApi api;
  final Device device;
  final String profile, name;
  final bool writable;
  final bool Function() current;

  @override
  State<ThemeLibraryScreen> createState() => _LibraryState();
}

class _LibraryState extends State<ThemeLibraryScreen> {
  ThemeLibrary? library;
  String? selected, problem;
  Json draft = {};
  Json? pending;
  bool busy = false, stale = false, copyOnly = false;
  int generation = 0;
  Json? get original => library?.themes[selected];
  bool get dirty =>
      copyOnly ||
      (original != null && draft.keys.any((k) => draft[k] != original![k]));
  bool get available => !busy && pending == null && !stale && widget.current();
  bool get editable => widget.writable && available;
  bool get valid => library != null && validThemeLook(draft, library!.fonts);

  @override
  void initState() {
    super.initState();
    load();
  }

  void select(String? id) {
    selected = id;
    draft = original == null ? {} : themeLook(original!);
    generation++;
    copyOnly = false;
    problem = null;
  }

  Future<void> load() async {
    if (busy || pending != null || !widget.current()) {
      return;
    }
    setState(() {
      busy = true;
      problem = null;
    });
    try {
      final result = await widget.api.themes(widget.device, widget.profile);
      if (!mounted || !widget.current()) {
        return;
      }
      final keep = dirty;
      library = result;
      stale = false;
      if (keep) {
        copyOnly = true;
        selected = null;
      } else {
        select(
          result.themes.containsKey(result.baseId)
              ? result.baseId
              : result.themes.keys.firstOrNull,
        );
      }
    } catch (e) {
      stale = true;
      problem = e is LiveError
          ? e.message
          : 'Could not load résumé themes. Reload to try again.';
    } finally {
      if (mounted) {
        setState(() {
          busy = false;
        });
      }
    }
  }

  Future<bool> confirm(String title, String message, String action) async {
    final answer = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(title),
        content: Text(message),
        scrollable: true,
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: Text(action),
          ),
        ],
      ),
    );
    return mounted && answer == true;
  }

  Future<void> save(Json change) async {
    if (!editable) {
      return;
    }
    final action = change['action'];
    if (action == 'UPDATE' || action == 'DELETE') {
      final remove = action == 'DELETE';
      if (!await confirm(
        remove
            ? 'Delete ${original!['name']}?'
            : 'Update ${original!['name']}?',
        remove
            ? 'This removes the theme for all profiles. Linked documents will use their profile theme. Sent snapshots stay unchanged.'
            : 'This changes the theme for every profile and live document using it. It also becomes the base theme for ${widget.name}.',
        remove ? 'Delete for everyone' : 'Update for everyone',
      )) {
        return;
      }
      change['confirmShared'] = true;
    }
    if (!mounted || !editable) {
      return;
    }
    await submit({'revision': library!.revision, ...change});
  }

  Future<void> submit(Json body) async {
    if (busy || !widget.writable || !widget.current()) {
      return;
    }
    setState(() {
      busy = true;
      problem = null;
    });
    try {
      await widget.api.changeTheme(widget.device, widget.profile, body);
    } catch (e) {
      if (!mounted) {
        return;
      }
      setState(() {
        busy = false;
        if (e is LiveError &&
            [400, 401, 403, 404, 409, 413, 422].contains(e.status)) {
          pending = null;
          stale = e.status != 400 && e.status != 413;
          problem = e.status == 409
              ? 'The profile or theme changed. Reload before saving.'
              : e.status == 413
              ? 'Choose a smaller theme file.'
              : e.message;
        } else {
          pending = body;
          problem =
              'Save unconfirmed. Retry the same change or leave and check the theme library.';
        }
      });
      return;
    }
    if (!mounted) {
      return;
    }
    setState(() {
      busy = false;
      pending = null;
      library = null;
      select(null);
    });
    await load();
  }

  Future<void> importFile() async {
    if (!editable || dirty) {
      return;
    }
    setState(() {
      busy = true;
      problem = null;
    });
    String? raw;
    try {
      final file = await FilePicker.pickFile(
        type: FileType.custom,
        allowedExtensions: const ['json'],
      );
      if (file == null || !mounted || !widget.current()) {
        return;
      }
      raw = await readThemeFile(file.readAsByteStream());
      if (!mounted || !widget.current()) {
        return;
      }
      final name = jsonDecode(raw)['theme']['name'] as String;
      if (!await confirm(
        'Import theme?',
        'Save “${name.trim().isEmpty ? 'My theme' : name}” in the shared library and use it for ${widget.name}?',
        'Import',
      )) {
        return;
      }
    } catch (_) {
      problem = 'Choose a Vitae theme file (versions 1–4, up to 16 KiB).';
      return;
    } finally {
      if (mounted) {
        setState(() {
          busy = false;
        });
      }
    }
    if (mounted) {
      await save({'action': 'IMPORT', 'file': raw});
    }
  }

  Future<void> exportFile() async {
    if (!available || !valid) {
      return;
    }
    setState(() {
      busy = true;
      problem = null;
    });
    try {
      await FilePicker.saveFile(
        fileName: themeFileName(draft['name']),
        mimeType: 'application/json',
        bytes: themeFileBytes(draft),
      );
    } catch (_) {
      problem = 'Could not save the theme file. Choose another location.';
    } finally {
      if (mounted) {
        setState(() {
          busy = false;
        });
      }
    }
  }

  Future<void> leave() async {
    if (busy) {
      return;
    }
    final uncertain = pending != null;
    if (await confirm(
          uncertain ? 'Leave without confirming?' : 'Discard theme edits?',
          uncertain
              ? 'Check the shared library before making another change.'
              : 'Your unsaved changes will be lost.',
          uncertain ? 'Leave' : 'Discard',
        ) &&
        mounted) {
      Navigator.pop(context);
    }
  }

  Widget text(String key, String label, {String? hint}) => Padding(
    padding: const EdgeInsets.only(top: 14),
    child: TextFormField(
      key: ValueKey((generation, key)),
      initialValue: draft[key],
      readOnly: !editable,
      decoration: InputDecoration(labelText: label, helperText: hint),
      onChanged: (value) => setState(() {
        draft[key] = value;
      }),
    ),
  );

  Widget option(String key, String label) {
    final fonts = key == 'headFont' || key == 'bodyFont';
    final items = fonts
        ? library!.fonts
        : {
            for (final v in themeOptions[key]!)
              v: v[0] + v.substring(1).replaceAll('_', ' ').toLowerCase(),
          };
    return Padding(
      padding: const EdgeInsets.only(top: 14),
      child: DropdownButtonFormField<String>(
        key: ValueKey((generation, key)),
        initialValue: draft[key],
        isExpanded: true,
        decoration: InputDecoration(labelText: label),
        items: [
          for (final item in items.entries)
            DropdownMenuItem(
              value: item.key,
              child: Text(item.value, overflow: TextOverflow.ellipsis),
            ),
        ],
        onChanged: editable
            ? (v) => setState(() {
                draft[key] = v;
              })
            : null,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final data = library;
    final custom = original?['builtIn'] == false;
    final active = widget.current();
    final colors = Theme.of(context).colorScheme;
    return PopScope<void>(
      canPop: !busy && !dirty && pending == null,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && !busy) {
          leave();
        }
      },
      child: Scaffold(
        appBar: AppBar(title: const Text('Résumé themes')),
        body: SafeArea(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(20),
            child: Center(
              child: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 620),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Text(
                      widget.name,
                      style: Theme.of(context).textTheme.headlineSmall,
                    ),
                    if (!active)
                      const Text(
                        'Connection changed. Reopen the theme library.',
                      ),
                    if (busy) const LinearProgressIndicator(),
                    if (problem != null)
                      Semantics(
                        liveRegion: true,
                        child: Text(
                          problem!,
                          style: TextStyle(color: colors.error),
                        ),
                      ),
                    if (stale && active)
                      OutlinedButton(
                        onPressed: busy ? null : load,
                        child: const Text('Reload library'),
                      ),
                    if (pending != null && active)
                      FilledButton(
                        onPressed: busy ? null : () => submit(pending!),
                        child: const Text('Retry same change'),
                      ),
                    if (data != null && active) ...[
                      const SizedBox(height: 8),
                      Text(
                        widget.writable
                            ? 'Themes are shared across profiles. Saving a theme also sets it as your base résumé theme.'
                            : 'This connection is read-only. You can export a theme.',
                      ),
                      const SizedBox(height: 16),
                      if (data.themes.isEmpty)
                        const Text(
                          'No saved themes. Import a theme to get started.',
                        ),
                      if (!copyOnly && data.themes.isNotEmpty)
                        DropdownButtonFormField<String>(
                          key: ValueKey((generation, 'library')),
                          initialValue: selected,
                          isExpanded: true,
                          decoration: const InputDecoration(
                            labelText: 'Saved theme',
                          ),
                          items: [
                            for (final item in data.themes.entries)
                              DropdownMenuItem(
                                value: item.key,
                                child: Text(
                                  '${item.value['name']}${item.key == data.baseId ? ' (base)' : ''}',
                                  overflow: TextOverflow.ellipsis,
                                ),
                              ),
                          ],
                          onChanged: !available || dirty
                              ? null
                              : (v) => setState(() => select(v)),
                        ),
                      if (copyOnly)
                        const Text(
                          'Your edits are still here. Save them as a new theme or discard them to see the current library.',
                        ),
                      Wrap(
                        spacing: 10,
                        runSpacing: 4,
                        children: [
                          if (widget.writable && !dirty)
                            TextButton(
                              onPressed: editable ? importFile : null,
                              child: const Text('Import theme'),
                            ),
                          if (draft.isNotEmpty)
                            TextButton(
                              onPressed: available && valid ? exportFile : null,
                              child: const Text('Export theme'),
                            ),
                          if (widget.writable && !dirty && selected != null)
                            TextButton(
                              onPressed: editable
                                  ? () => save({
                                      'action': 'DUPLICATE',
                                      'id': selected,
                                    })
                                  : null,
                              child: const Text('Duplicate theme'),
                            ),
                          if (widget.writable && custom && !dirty)
                            TextButton(
                              onPressed: editable
                                  ? () => save({
                                      'action': 'DELETE',
                                      'id': selected,
                                    })
                                  : null,
                              child: const Text('Delete theme'),
                            ),
                        ],
                      ),
                      if (draft.isNotEmpty) ...[
                        text('name', 'Theme name', hint: 'Up to 60 characters'),
                        text('accent', 'Accent color', hint: '#1f6f5c'),
                        text(
                          'highlight',
                          'Highlight color',
                          hint: 'Optional, e.g. #f6b27a',
                        ),
                        if (valid)
                          Padding(
                            padding: const EdgeInsets.symmetric(vertical: 12),
                            child: Row(
                              children: [
                                for (final key in ['accent', 'highlight'])
                                  if (draft[key] != '')
                                    Expanded(
                                      child: ColoredBox(
                                        color: Color(
                                          int.parse(
                                            'ff${(draft[key] as String).substring(1)}',
                                            radix: 16,
                                          ),
                                        ),
                                        child: const SizedBox(height: 12),
                                      ),
                                    ),
                              ],
                            ),
                          ),
                        ExpansionTile(
                          tilePadding: EdgeInsets.zero,
                          title: const Text('Typography and layout'),
                          children: [
                            option('headFont', 'Heading font'),
                            option('bodyFont', 'Body font'),
                            option('layout', 'Layout'),
                            option('align', 'Alignment'),
                            option('density', 'Spacing'),
                            option('headingStyle', 'Section headings'),
                            option('headerStyle', 'Header'),
                            option('sidebarStyle', 'Sidebar'),
                            option('dateStyle', 'Dates'),
                            option('languageStyle', 'Language levels'),
                          ],
                        ),
                        ExpansionTile(
                          tilePadding: EdgeInsets.zero,
                          title: const Text('Photo and decoration'),
                          children: [
                            option('photoShape', 'Photo shape'),
                            option('photoPosition', 'Photo position'),
                            option('photoSize', 'Photo size'),
                            option('pageStyle', 'Page background'),
                            option('nameStyle', 'Name style'),
                            text(
                              'word',
                              'Side text',
                              hint: 'Up to 24 characters',
                            ),
                            for (final flag in themeFlags.entries)
                              SwitchListTile(
                                contentPadding: EdgeInsets.zero,
                                title: Text(flag.value),
                                value: draft[flag.key],
                                onChanged: editable
                                    ? (v) => setState(() {
                                        draft[flag.key] = v;
                                      })
                                    : null,
                              ),
                          ],
                        ),
                        if (!valid)
                          Text(
                            'Check the name, side text and six-digit hex colors.',
                            style: TextStyle(color: colors.error),
                          ),
                        if (widget.writable) ...[
                          const SizedBox(height: 12),
                          if (custom && dirty)
                            FilledButton(
                              onPressed: editable && valid
                                  ? () => save({
                                      'action': 'UPDATE',
                                      'id': selected,
                                      'theme': themeLook(draft),
                                    })
                                  : null,
                              child: const Text('Update shared theme'),
                            ),
                          OutlinedButton(
                            onPressed: editable && valid
                                ? () => save({
                                    'action': 'CREATE',
                                    'theme': themeLook(draft),
                                  })
                                : null,
                            child: const Text('Save as new theme'),
                          ),
                          if (dirty && pending == null)
                            TextButton(
                              onPressed: busy
                                  ? null
                                  : () => setState(
                                      () => select(
                                        selected ??
                                            (data.themes.containsKey(
                                                  data.baseId,
                                                )
                                                ? data.baseId
                                                : data.themes.keys.firstOrNull),
                                      ),
                                    ),
                              child: const Text('Discard edits'),
                            ),
                        ],
                      ],
                    ],
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
