import 'package:flutter/material.dart';

import '../data/live_api.dart';
import 'custom_forms.dart';

typedef _Change = ({Json body, String key});

class CustomSectionsScreen extends StatefulWidget {
  const CustomSectionsScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.writable,
    this.changeFormat = false,
    this.current,
  });
  final LiveApi api;
  final Device device;
  final String profile;
  final bool writable;
  final bool changeFormat;
  final bool Function()? current;
  @override
  State<CustomSectionsScreen> createState() => _CustomSectionsState();
}

class _CustomSectionsState extends State<CustomSectionsScreen> {
  List<Json> headings = [];
  String? selected, error;
  Json? section;
  _Change? pending, removed;
  Widget? draft;
  bool busy = false;
  bool get ready => !busy && error == null;
  bool get active => widget.current?.call() ?? true;
  bool get writable => ready && widget.writable && active;
  List<Json> get items =>
      (section?['items'] as List?)?.cast<Json>() ?? const [];
  Json get scope => {
    'sectionId': section!['id'],
    'revision': section!['revision'],
  };

  @override
  void initState() {
    super.initState();
    _load(null);
  }

  Future<void> _load(String? id, {String? createdItem}) async {
    if (busy || !active) return;
    setState(() {
      busy = true;
      error = null;
      selected = id;
      section = null;
      headings = [];
    });
    Json? detail;
    List<Json> list = [];
    try {
      if (id == null) {
        list = await widget.api.customSections(widget.device, widget.profile);
      } else {
        detail = await widget.api.customSection(
          widget.device,
          widget.profile,
          id,
        );
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        error = e is LiveError
            ? e.message
            : 'Could not load custom sections. Reload to try again.';
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      section = detail;
      headings = list;
      busy = false;
      // An interrupted removal may have committed. Only its original receipt
      // can restore it, and only while the original snapshot is retained.
      final request = pending;
      if (request != null && _absent(request)) removed = request;
      if (removed != null && _inScope(removed!) && !_absent(removed!)) {
        removed = null;
      }
      pending = null;
    });
    if (createdItem != null) {
      final item = items.where((row) => row['id'] == createdItem).firstOrNull;
      if (item != null) await _editItem(item);
    }
  }

  bool _inScope(_Change r) => r.body['action'] == 'REMOVE'
      ? selected == null
      : r.body['action'] == 'REMOVE_ITEM' && r.body['sectionId'] == selected;

  bool _absent(_Change r) {
    if (!_inScope(r)) return false;
    final row = r.body[selected == null ? 'section' : 'item'] as Json;
    return !(selected == null ? headings : items).any(
      (v) => v['id'] == row['id'],
    );
  }

  void _reload() =>
      _load(pending?.body['action'] == 'REMOVE' ? null : selected);

  Future<void> _send(Json body, {String? key}) async {
    if (!widget.writable ||
        !active ||
        body['action'] == 'FORMAT' && !widget.changeFormat ||
        busy ||
        (!ready && !identical(body, pending?.body))) {
      return;
    }
    final request = (body: body, key: key ?? draftKey());
    final action = body['action'] as String;
    setState(() {
      busy = true;
      error = null;
    });
    String? created;
    try {
      if (action == 'FORMAT') {
        await widget.api.changeCustomFormat(
          widget.device,
          widget.profile,
          body,
          request.key,
        );
      } else {
        created = await widget.api.changeCustomSection(
          widget.device,
          widget.profile,
          body,
          request.key,
        );
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        // Keep the original preview across retries. A failed reload may
        // already have cleared the section and its format.
        if (pending == null && action == 'SAVE_ITEM') {
          draft = CustomItemForm(
            item: body['item'] as Json,
            format: section!['format'] as String,
            writable: false,
          );
        } else if (pending == null &&
            (action == 'SAVE' || action == 'CREATE' || action == 'FORMAT')) {
          draft = CustomSectionForm(
            section: {...?section, ...body},
            writable: false,
          );
        }
        if (e is LiveError &&
            [400, 401, 403, 404, 409, 413, 415, 422].contains(e.status)) {
          pending = null;
          error = action == 'FORMAT' && e.status == 409
              ? 'The section or its drafts changed, or another edit is in progress. Reload before changing the format.'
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
      busy = false;
      pending = null;
      if (action == 'SAVE_ITEM' ||
          action == 'SAVE' ||
          action == 'CREATE' ||
          action == 'FORMAT') {
        draft = null;
      }
      if (action == 'REMOVE' || action == 'REMOVE_ITEM') removed = request;
      if (action == 'RESTORE' || action == 'RESTORE_ITEM') removed = null;
    });
    final target = switch (action) {
      'REMOVE' => null,
      'RESTORE' => body['section']['id'] as String,
      'CREATE' => created,
      _ => selected,
    };
    await _load(target, createdItem: action == 'CREATE_ITEM' ? created : null);
  }

  Future<Json?> _form(Widget form) => Navigator.push<Json>(
    context,
    MaterialPageRoute<Json>(builder: (_) => form),
  );

  Future<void> _editSection() async {
    if (!ready || !active) return;
    final original = section;
    final edit = await _form(
      CustomSectionForm(
        section: section,
        writable: widget.writable,
        preview: original == null || !widget.changeFormat || !writable
            ? null
            : () async {
                if (!mounted || !writable || !identical(section, original)) {
                  throw const LiveError(
                    'Connection changed. Reopen the section.',
                  );
                }
                final result = await widget.api.customFormatPreview(
                  widget.device,
                  widget.profile,
                  original['id'] as String,
                  original['revision'] as String,
                );
                if (!mounted || !writable || !identical(section, original)) {
                  throw const LiveError(
                    'Connection changed. Reopen the section.',
                  );
                }
                return result;
              },
      ),
    );
    if (!mounted ||
        !writable ||
        edit == null ||
        !identical(original, section)) {
      return;
    }
    if (section == null) {
      await _send({'action': 'CREATE', ...edit});
    } else if (edit['format'] != original!['format']) {
      if (widget.changeFormat && edit['confirmDrafts'] == true) {
        await _send({'action': 'FORMAT', ...scope, ...edit});
      }
    } else {
      await _send({
        'action': 'SAVE',
        ...scope,
        'title': edit['title'],
        'countsAs': edit['countsAs'],
      });
    }
  }

  Future<void> _editItem(Json row) async {
    if (!ready) return;
    final edit = await _form(
      CustomItemForm(
        item: row,
        format: section!['format'] as String,
        writable: widget.writable,
      ),
    );
    if (mounted && writable && edit != null) {
      await _send({'action': 'SAVE_ITEM', ...scope, 'item': edit});
    }
  }

  Future<void> _remove([Json? row]) async {
    if (!writable) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text(
          row == null ? 'Delete “${section!['title']}”?' : 'Remove this item?',
        ),
        content: Text(
          row == null
              ? 'This removes the section and all ${items.length} items from your profile. You can undo the last removal while Custom sections is open.'
              : 'You can undo the last removal while Custom sections is open. Undo puts the item at the end.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: Text(row == null ? 'Delete' : 'Remove'),
          ),
        ],
      ),
    );
    if (!mounted || confirmed != true || !writable) return;
    await _send(
      row == null
          ? {'action': 'REMOVE', 'section': section}
          : {'action': 'REMOVE_ITEM', ...scope, 'item': row},
    );
  }

  void _move(int index, int delta) {
    if (!writable) return;
    final ids = [for (final row in items) row['id'] as String];
    final moving = ids.removeAt(index);
    ids.insert(index + delta, moving);
    _send({'action': 'REORDER', ...scope, 'ids': ids});
  }

  Widget _item(Json row, int index) {
    final title = (row['title'] as String).trim();
    return ListTile(
      key: ValueKey(row['id'] as String),
      title: Text(
        title.isEmpty ? 'Untitled item' : title,
        maxLines: 3,
        overflow: TextOverflow.ellipsis,
      ),
      subtitle: Text(
        row['onResumes'] == true ? 'On resumes' : 'Hidden from resumes',
      ),
      enabled: ready,
      onTap: () => _editItem(row),
      trailing: widget.writable
          ? PopupMenuButton<String>(
              enabled: writable,
              tooltip: 'Manage item',
              onSelected: (value) {
                if (value == 'remove') {
                  _remove(row);
                } else {
                  _move(index, value == 'up' ? -1 : 1);
                }
              },
              itemBuilder: (_) => [
                if (index > 0)
                  const PopupMenuItem(value: 'up', child: Text('Move up')),
                if (index + 1 < items.length)
                  const PopupMenuItem(value: 'down', child: Text('Move down')),
                const PopupMenuItem(value: 'remove', child: Text('Remove')),
              ],
            )
          : const Icon(Icons.chevron_right),
    );
  }

  Future<void> _back() async {
    if (busy) return;
    if (pending != null) {
      final leave = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: const Text('Leave without checking?'),
          content: const Text(
            'The change may have been saved. Leaving clears the retry request. Reload before repeating the change.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Stay'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(context, true),
              child: const Text('Leave'),
            ),
          ],
        ),
      );
      if (!mounted || leave != true) return;
      pending = null;
    }
    if (selected == null) {
      Navigator.pop(context);
    } else {
      await _load(null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final detail = selected != null;
    final rows = items;
    final current = section;
    if (!active) {
      return Scaffold(
        appBar: AppBar(title: const Text('Custom sections')),
        body: const SafeArea(
          child: Text('Connection changed. Reopen Custom sections.'),
        ),
      );
    }
    return PopScope<void>(
      canPop: !busy && !detail && pending == null,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && (detail || pending != null)) _back();
      },
      child: Scaffold(
        appBar: AppBar(
          title: Text(current?['title'] as String? ?? 'Custom sections'),
          leading: detail
              ? IconButton(
                  tooltip: 'All sections',
                  icon: const Icon(Icons.arrow_back),
                  onPressed: busy ? null : _back,
                )
              : null,
          actions: [
            if (widget.writable)
              IconButton(
                icon: const Icon(Icons.add),
                tooltip: detail ? 'Add item' : 'Add section',
                onPressed: !writable
                    ? null
                    : !detail
                    ? _editSection
                    : rows.length >= 500
                    ? null
                    : () => _send({
                        'action': 'CREATE_ITEM',
                        ...scope,
                        'title': '',
                      }),
              ),
            IconButton(
              tooltip: 'Reload',
              icon: const Icon(Icons.refresh),
              onPressed: busy ? null : _reload,
            ),
          ],
        ),
        body: SafeArea(
          child: ListView(
            key: ValueKey((selected, error != null, removed?.key)),
            children: [
              if (busy) const LinearProgressIndicator(),
              if (error != null)
                ListTile(
                  title: Text(error!),
                  subtitle: Wrap(
                    children: [
                      if (pending case final retry?)
                        TextButton(
                          onPressed: () => _send(retry.body, key: retry.key),
                          child: const Text('Retry change'),
                        ),
                      TextButton(
                        onPressed: _reload,
                        child: const Text('Reload sections'),
                      ),
                    ],
                  ),
                ),
              if (draft case final edit?)
                ListTile(
                  title: const Text('View unconfirmed edit'),
                  subtitle: const Text(
                    'Copy it before saving another edit or leaving Custom sections.',
                  ),
                  onTap: busy ? null : () => _form(edit),
                ),
              if (removed case final deletion?
                  when _inScope(deletion) && widget.writable)
                ListTile(
                  title: Text(detail ? 'Item removed.' : 'Section deleted.'),
                  trailing: TextButton(
                    onPressed: writable
                        ? () => _send({
                            ...deletion.body,
                            'action': detail ? 'RESTORE_ITEM' : 'RESTORE',
                          }, key: deletion.key)
                        : null,
                    child: const Text('Undo'),
                  ),
                ),
              if (!detail && ready && headings.isEmpty)
                const ListTile(title: Text('No custom sections saved.')),
              for (final h in headings)
                ListTile(
                  title: Text(h['title'] as String),
                  trailing: const Icon(Icons.chevron_right),
                  enabled: ready,
                  onTap: () => _load(h['id'] as String),
                ),
              if (current != null) ...[
                ListTile(
                  title: Text(
                    widget.writable ? 'Edit section' : 'Section details',
                  ),
                  subtitle: Text(
                    '${customSectionFormats[current['format']]} · ${rows.length} ${rows.length == 1 ? 'item' : 'items'}',
                  ),
                  trailing: const Icon(Icons.chevron_right),
                  enabled: ready,
                  onTap: _editSection,
                ),
                const Divider(),
                if (rows.isEmpty)
                  const ListTile(title: Text('No items saved.')),
                if (rows.length >= 500)
                  const ListTile(
                    title: Text('Mobile sections support up to 500 items.'),
                  ),
                for (final (index, row) in rows.indexed) _item(row, index),
                if (widget.writable)
                  TextButton(
                    onPressed: writable ? () => _remove() : null,
                    child: const Text('Delete section'),
                  ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
