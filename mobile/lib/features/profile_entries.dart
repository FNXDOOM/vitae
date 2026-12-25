import 'package:flutter/material.dart';

import '../data/live_api.dart';
import 'entry_order_dialog.dart';
import 'experience_skills.dart';
import 'profile_entry_form.dart';
import 'reference_form.dart';
import 'resume_entry_form.dart';

typedef _EntryRequest = ({Json body, String key});

class ProfileEntriesScreen extends StatefulWidget {
  const ProfileEntriesScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.section,
    required this.writable,
    this.canLinkSkills = false,
    this.readOrder = false,
    this.canOrder = false,
  });
  final LiveApi api;
  final Device device;
  final String profile;
  final EntrySection section;
  final bool writable, canLinkSkills, readOrder, canOrder;

  @override
  State<ProfileEntriesScreen> createState() => _ProfileEntriesState();
}

class _ProfileEntriesState extends State<ProfileEntriesScreen> {
  ProfileEntries? data;
  EntryOrder? order;
  _EntryRequest? pending, removed;
  Json? unsaved;
  String? error;
  bool busy = false;

  bool get ready => !busy && data != null && error == null;
  bool get project => widget.section == EntrySection.projects;
  bool get dated => project || widget.section == EntrySection.education;
  bool get canLink => project && widget.writable && widget.canLinkSkills;
  String get label => widget.section.label;

  @override
  void initState() {
    super.initState();
    _load();
  }

  String _title(Json item) {
    final title = (item[widget.section.titleField] as String).trim();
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
        section: widget.section,
      );
      if (!mounted) return;
      final savedOrder = widget.readOrder && dated
          ? await widget.api.applyEntryOrder<Json>(
              widget.device,
              widget.profile,
              widget.section.name,
              page.items,
              id: (row) => row['id'] as String,
              revision: (row) => row['revision'] as String,
            )
          : null;
      if (!mounted) return;
      Json? first;
      if (created != null) {
        final index = page.items.indexWhere((row) => row['id'] == created);
        if (index < 0) {
          throw const FormatException('Created entry unavailable.');
        }
        first = page.items[index];
        if (dated && savedOrder == null) {
          page.items.removeAt(index);
          page.items.insert(0, first);
        }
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
        order = savedOrder;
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
    final writable = widget.writable && !preview;
    final edit = await Navigator.push<Json>(
      context,
      MaterialPageRoute<Json>(
        builder: (_) => switch (widget.section) {
          EntrySection.references => ReferenceForm(
            entry: row,
            writable: writable,
          ),
          EntrySection.certifications ||
          EntrySection.publications => ResumeEntryForm(
            certification: widget.section == EntrySection.certifications,
            entry: row,
            writable: writable,
          ),
          EntrySection.projects || EntrySection.education => ProfileEntryForm(
            project: project,
            entry: row,
            writable: writable,
          ),
        },
      ),
    );
    if (mounted && !preview && edit != null && ready) {
      await _send({'action': 'SAVE', 'entry': edit});
    }
  }

  Future<void> _orderEntries() async {
    final current = order;
    if (!ready || current == null || !widget.canOrder || !widget.writable) {
      return;
    }
    final ids = await showDialog<List<String>>(
      context: context,
      builder: (_) => EntryOrderDialog(
        manual: current.manual,
        labels: {
          for (final row in data!.items)
            row['id'] as String: [
              _title(row),
              if (!project && row['school'] != '') row['school'],
              if (row['startYear'] != null) row['startYear'],
            ].join(' · '),
        },
      ),
    );
    if (mounted && ready && ids != null && identical(current, order)) {
      await _send(current.change(ids));
    }
  }

  Future<void> _send(Json body, {String? key}) async {
    if (!widget.writable ||
        busy ||
        (!ready && !identical(pending?.body, body))) {
      return;
    }
    final action = body['action'];
    final ordering = body.containsKey('order');
    if (ordering && (order == null || !widget.canOrder)) return;
    if ((action == 'LINK' || action == 'ATTACH') && !canLink) return;
    final request = (body: body, key: key ?? draftKey());
    setState(() {
      busy = true;
      error = null;
    });
    String? id;
    try {
      if (ordering) {
        await widget.api.changeEntryOrder(
          widget.device,
          widget.profile,
          widget.section.name,
          body,
          request.key,
        );
      } else {
        id = await widget.api.changeProfileEntry(
          widget.device,
          widget.profile,
          body,
          request.key,
          section: widget.section,
        );
      }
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
    if (widget.section.ordered && (action == 'up' || action == 'down')) {
      final rows = data!.items;
      final index = rows.indexOf(item);
      final target = index + (action == 'up' ? -1 : 1);
      if (index < 0 || target < 0 || target >= rows.length) return;
      final previous = [for (final row in rows) row['id'] as String];
      final ids = previous.toList();
      final moving = ids.removeAt(index);
      ids.insert(target, moving);
      await _send({'action': 'REORDER', 'previousIds': previous, 'ids': ids});
      return;
    }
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
          'You can undo the last removal while this screen is open.${project ? ' Skills stay in your profile.' : ''}${widget.section.ordered || widget.section == EntrySection.references ? ' Undo puts the entry at the end.' : ''}',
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
      if (widget.section == EntrySection.references)
        for (final field in ['relation', 'company'])
          if ((row[field] as String).trim().isNotEmpty) row[field] as String,
      if (widget.section == EntrySection.certifications) ...[
        if ((row['issuer'] as String).isNotEmpty) row['issuer'] as String,
        if (row['year'] != null) '${row['year']}',
      ],
      if (widget.section.ordered)
        row['onResumes'] == true ? 'On resumes' : 'Hidden from resumes',
      if (widget.section == EntrySection.education &&
          (row['school'] as String).isNotEmpty)
        row['school'] as String,
      if (row['startYear'] != null) '${row['startYear']}',
      if (row['current'] == true)
        'Present'
      else if (row['endYear'] != null)
        '${row['endYear']}',
      if (canLink) 'Skills: ${(row['skillIds'] as List).length}',
    ];
    return ListTile(
      key: ValueKey(row['id'] as String),
      enabled: ready,
      title: Text(_title(row), maxLines: 3, overflow: TextOverflow.ellipsis),
      subtitle: details.isEmpty ? null : Text(details.join(' · ')),
      onTap: () => _open(row),
      trailing: widget.writable
          ? PopupMenuButton<String>(
              tooltip: 'Manage $label',
              enabled: ready,
              onSelected: (action) => _action(row, action),
              itemBuilder: (_) => [
                if (widget.section.ordered && row != data!.items.first)
                  const PopupMenuItem(value: 'up', child: Text('Move up')),
                if (widget.section.ordered && row != data!.items.last)
                  const PopupMenuItem(value: 'down', child: Text('Move down')),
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
          title: Text(widget.section.title),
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
              if (order case final current?)
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 16),
                  child: EntryOrderControls(
                    manual: current.manual,
                    canChange:
                        widget.writable &&
                        widget.canOrder &&
                        (items!.isNotEmpty || current.manual),
                    onChange: ready ? _orderEntries : null,
                  ),
                )
              else if (dated &&
                  widget.readOrder &&
                  items != null &&
                  items.length > 1000)
                const ListTile(
                  title: Text(
                    'Use the web editor to order more than 1,000 entries.',
                  ),
                ),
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
                    widget.section == EntrySection.education
                        ? 'No education entries saved.'
                        : 'No ${widget.section.name} saved.',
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
