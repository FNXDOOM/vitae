import 'package:flutter/material.dart';

import '../data/live_api.dart';
import 'experience_skills.dart';
import 'profile_entry_form.dart';

typedef _EntryRequest = ({Json body, String key});

class ProfileEntriesScreen extends StatefulWidget {
  const ProfileEntriesScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.project,
    required this.writable,
    this.canLinkSkills = false,
  });
  final LiveApi api;
  final Device device;
  final String profile;
  final bool project, writable, canLinkSkills;

  @override
  State<ProfileEntriesScreen> createState() => _ProfileEntriesState();
}

class _ProfileEntriesState extends State<ProfileEntriesScreen> {
  ProfileEntries? data;
  _EntryRequest? pending, removed;
  Json? unsaved;
  String? error;
  bool busy = false;

  bool get ready => !busy && data != null && error == null;
  bool get canLink => widget.project && widget.writable && widget.canLinkSkills;
  String get label => widget.project ? 'project' : 'education entry';

  @override
  void initState() {
    super.initState();
    _load();
  }

  String _title(Json item) {
    final title = (item[widget.project ? 'name' : 'degree'] as String).trim();
    return title.isEmpty ? 'Untitled $label' : title;
  }

  Future<void> _load({String? created}) async {
    if (busy) return;
    setState(() {
      busy = true;
      error = null;
    });
    try {
      final page = await widget.api.profileEntries(
        widget.device,
        widget.profile,
        project: widget.project,
      );
      if (!mounted) return;
      Json? first;
      if (created != null) {
        final index = page.items.indexWhere((row) => row['id'] == created);
        if (index < 0) {
          throw const FormatException('Created entry unavailable.');
        }
        first = page.items.removeAt(index);
        page.items.insert(0, first);
      }
      bool present(_EntryRequest r) =>
          page.items.any((row) => row['id'] == r.body['entry']['id']);
      setState(() {
        final request = pending;
        if (request != null &&
            request.body['action'] == 'REMOVE' &&
            !present(request)) {
          removed = request;
        }
        if (removed != null && present(removed!)) removed = null;
        data = page;
        pending = null;
        busy = false;
      });
      if (first != null) await _open(first);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        error = e is LiveError
            ? e.message
            : 'Could not load entries. Check the connection and reload.';
        busy = false;
      });
    }
  }

  Future<void> _open(Json row, {bool preview = false}) async {
    if (!preview && !ready) return;
    final edit = await Navigator.push<Json>(
      context,
      MaterialPageRoute<Json>(
        builder: (_) => ProfileEntryForm(
          project: widget.project,
          entry: row,
          writable: widget.writable && !preview,
        ),
      ),
    );
    if (mounted && !preview && edit != null && ready) {
      await _send({'action': 'SAVE', 'entry': edit});
    }
  }

  Future<void> _send(Json body, {String? key}) async {
    if (!widget.writable ||
        busy ||
        (!ready && !identical(pending?.body, body))) {
      return;
    }
    final action = body['action'];
    if ((action == 'LINK' || action == 'ATTACH') && !canLink) return;
    final request = (body: body, key: key ?? draftKey());
    setState(() {
      busy = true;
      error = null;
    });
    String? id;
    try {
      id = await widget.api.changeProfileEntry(
        widget.device,
        widget.profile,
        body,
        request.key,
        project: widget.project,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        if (action == 'SAVE') unsaved = body['entry'] as Json;
        if (e is LiveError && e.status >= 400 && e.status < 500) {
          pending = null;
          error = e.message;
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
      if (action == 'SAVE') unsaved = null;
      if (action == 'REMOVE') removed = request;
      if (action == 'RESTORE') removed = null;
    });
    await _load(created: id);
  }

  Future<void> _action(Json item, String action) async {
    if (!ready || !widget.writable) return;
    if (action == 'skills' && canLink) {
      final change = await showDialog<Json>(
        context: context,
        builder: (_) => EntrySkillsDialog(
          title: 'Project skills',
          skills: data!.skills,
          skillIds: List<String>.from(item['skillIds'] as List),
        ),
      );
      if (mounted && change != null) await _send({...change, 'entry': item});
      return;
    }
    if (action != 'remove') return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove this $label?'),
        content: Text(
          'You can undo the last removal while this screen is open.${widget.project ? ' Skills stay in your profile.' : ''}',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove'),
          ),
        ],
      ),
    );
    if (mounted && confirmed == true) {
      await _send({'action': 'REMOVE', 'entry': item});
    }
  }

  Widget _tile(Json row) {
    final details = <String>[
      if (!widget.project && (row['school'] as String).isNotEmpty)
        row['school'] as String,
      if (row['startYear'] != null) '${row['startYear']}',
      if (row['current'] == true)
        'Present'
      else if (row['endYear'] != null)
        '${row['endYear']}',
      if (canLink) 'Skills: ${(row['skillIds'] as List).length}',
    ];
    return ListTile(
      key: ValueKey(row['id']),
      enabled: ready,
      title: Text(_title(row)),
      subtitle: details.isEmpty ? null : Text(details.join(' · ')),
      onTap: () => _open(row),
      trailing: widget.writable
          ? PopupMenuButton<String>(
              tooltip: 'Manage $label',
              enabled: ready,
              onSelected: (action) => _action(row, action),
              itemBuilder: (_) => [
                if (canLink)
                  const PopupMenuItem(
                    value: 'skills',
                    child: Text('Manage skills'),
                  ),
                const PopupMenuItem(value: 'remove', child: Text('Remove')),
              ],
            )
          : const Icon(Icons.chevron_right),
    );
  }

  @override
  Widget build(BuildContext context) {
    final items = data?.items;
    return PopScope<void>(
      canPop: !busy,
      child: Scaffold(
        appBar: AppBar(
          title: Text(widget.project ? 'Projects' : 'Education'),
          actions: [
            if (widget.writable)
              IconButton(
                tooltip: 'Add $label',
                icon: const Icon(Icons.add),
                onPressed: ready ? () => _send({'action': 'CREATE'}) : null,
              ),
            IconButton(
              tooltip: 'Reload',
              icon: const Icon(Icons.refresh),
              onPressed: busy ? null : () => _load(),
            ),
          ],
        ),
        body: SafeArea(
          child: ListView(
            key: ValueKey((
              error != null,
              removed?.key,
              items?.firstOrNull?['id'],
            )),
            padding: const EdgeInsets.symmetric(vertical: 8),
            children: [
              if (busy) const LinearProgressIndicator(),
              if (error != null)
                ListTile(
                  title: Text(error!),
                  subtitle: Wrap(
                    children: [
                      if (pending case final request?)
                        TextButton(
                          onPressed: busy
                              ? null
                              : () => _send(request.body, key: request.key),
                          child: const Text('Retry change'),
                        ),
                      TextButton(
                        onPressed: busy ? null : () => _load(),
                        child: const Text('Reload entries'),
                      ),
                    ],
                  ),
                ),
              if (unsaved case final draft?)
                ListTile(
                  title: const Text('Your last edit was not confirmed.'),
                  subtitle: const Text(
                    'Copy it before leaving or saving another entry.',
                  ),
                  onTap: busy ? null : () => _open(draft, preview: true),
                  trailing: const Icon(Icons.visibility_outlined),
                ),
              if (removed case final deletion? when widget.writable)
                ListTile(
                  title: Text(
                    '${_title(deletion.body['entry'] as Json)} removed.',
                  ),
                  trailing: TextButton(
                    onPressed: ready
                        ? () => _send({
                            ...deletion.body,
                            'action': 'RESTORE',
                          }, key: deletion.key)
                        : null,
                    child: const Text('Undo'),
                  ),
                ),
              if (items != null && items.isEmpty)
                ListTile(
                  title: Text(
                    widget.project
                        ? 'No projects saved.'
                        : 'No education entries saved.',
                  ),
                ),
              if (items != null)
                for (final row in items) _tile(row),
            ],
          ),
        ),
      ),
    );
  }
}
