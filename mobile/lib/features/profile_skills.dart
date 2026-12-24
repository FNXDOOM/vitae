import 'package:flutter/material.dart';
import '../data/live_api.dart';
import 'skill_order.dart';

class ProfileSkillsScreen extends StatefulWidget {
  const ProfileSkillsScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.name,
    required this.writable,
    this.canRenameGroup = false,
    this.canOrder = false,
  });
  final LiveApi api;
  final Device device;
  final String profile, name;
  final bool writable;
  final bool canRenameGroup;
  final bool canOrder;
  @override
  State<ProfileSkillsScreen> createState() => _ProfileSkillsState();
}

class _ProfileSkillsState extends State<ProfileSkillsScreen> {
  SkillList? list;
  bool busy = false;
  String? message;

  @override
  void initState() {
    super.initState();
    load();
  }

  Future<void> load() async {
    if (busy) return;
    setState(() {
      busy = true;
      message = null;
      list = null;
    });
    try {
      final result = await widget.api.skills(widget.device, widget.profile);
      if (mounted) {
        setState(() => list = result);
      }
    } catch (_) {
      if (mounted) {
        setState(
          () => message =
              'Could not read skills. Refresh or check the profile on the web.',
        );
      }
    } finally {
      if (mounted) {
        setState(() => busy = false);
      }
    }
  }

  Future<void> change(String action, [ProfileSkill? item]) async {
    final snapshot = list;
    if (snapshot == null || busy || !widget.writable) return;
    final remove = action == 'REMOVE';
    final rename = action == 'RENAME_GROUP';
    final source = item?.group ?? '';
    if (rename && (!widget.canRenameGroup || source.isEmpty)) return;
    final count = rename
        ? snapshot.items.where((skill) => skill.group == source).length
        : 0;
    var name = item?.name ?? '';
    var group = item?.group ?? '';
    final form = GlobalKey<FormState>();
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text(
          rename
              ? 'Rename group'
              : remove
              ? 'Remove $name?'
              : item == null
              ? 'Add a skill'
              : 'Group $name',
        ),
        content: remove
            ? Text(
                'This also removes the skill from roles and projects in ${widget.name}.',
              )
            : Form(
                key: form,
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    if (rename)
                      Text(
                        'This changes the group for $count ${count == 1 ? "skill" : "skills"} in ${widget.name}.',
                      ),
                    if (item == null)
                      const Text(
                        'An existing skill moves to this group. Leave the group blank to ungroup it.',
                      ),
                    if (item == null)
                      TextFormField(
                        autofocus: true,
                        decoration: const InputDecoration(labelText: 'Skill'),
                        onChanged: (value) => name = value.trim(),
                        validator: (_) => name.isEmpty || name.length > 100
                            ? 'Use 1 to 100 characters.'
                            : null,
                      ),
                    TextFormField(
                      initialValue: group,
                      decoration: InputDecoration(
                        labelText: rename
                            ? 'New group name'
                            : 'Group (optional)',
                      ),
                      onChanged: (value) => group = value.trim(),
                      validator: (_) {
                        if (rename && group.isEmpty) {
                          return 'Give the group a name.';
                        }
                        if (rename && group == source) {
                          return 'Enter a different name.';
                        }
                        return group.length > 60 ||
                                group.contains(RegExp(r'[:·\r\n]'))
                            ? 'Use up to 60 characters without : or ·.'
                            : null;
                      },
                    ),
                  ],
                ),
              ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () {
              if (remove || form.currentState!.validate()) {
                Navigator.pop(ctx, true);
              }
            },
            child: Text(
              rename
                  ? 'Rename'
                  : remove
                  ? 'Remove'
                  : 'Save',
            ),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        busy ||
        list?.revision != snapshot.revision) {
      return;
    }
    if (rename && snapshot.items.any((skill) => skill.group == group)) {
      final merge = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          scrollable: true,
          title: const Text('Merge groups?'),
          content: Text(
            'Move all skills from “$source” into the existing “$group” group?',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('Merge'),
            ),
          ],
        ),
      );
      if (!mounted ||
          merge != true ||
          busy ||
          list?.revision != snapshot.revision) {
        return;
      }
    }
    setState(() {
      busy = true;
      list = null;
    });
    try {
      await widget.api.changeSkill(
        widget.device,
        widget.profile,
        snapshot.revision,
        action,
        (name: name, group: group),
        fromGroup: rename ? source : null,
      );
    } catch (_) {
      if (mounted) {
        setState(() {
          busy = false;
          message =
              'Change unconfirmed. Refresh to check the current skill list.';
        });
      }
      return;
    }
    if (!mounted) return;
    busy = false;
    await load();
  }

  Future<void> editOrder() async {
    if (!widget.writable || !widget.canOrder || busy) return;
    await Navigator.push<void>(
      context,
      MaterialPageRoute(
        builder: (_) => SkillOrderScreen(
          api: widget.api,
          device: widget.device,
          profile: widget.profile,
          name: widget.name,
        ),
      ),
    );
    if (mounted) await load();
  }

  @override
  Widget build(BuildContext context) {
    final items = list?.items;
    return Scaffold(
      appBar: AppBar(
        title: Text('Skills · ${widget.name}'),
        actions: [
          IconButton(
            tooltip: 'Refresh skills',
            onPressed: busy ? null : load,
            icon: const Icon(Icons.refresh),
          ),
        ],
      ),
      body: SafeArea(
        child: Column(
          children: [
            if (busy) const LinearProgressIndicator(),
            if (message != null)
              Padding(padding: const EdgeInsets.all(20), child: Text(message!)),
            if (items != null) ...[
              if (widget.writable)
                Wrap(
                  children: [
                    TextButton.icon(
                      onPressed: () => change('ADD'),
                      icon: const Icon(Icons.add),
                      label: const Text('Add skill'),
                    ),
                    if (widget.canOrder)
                      TextButton.icon(
                        onPressed: editOrder,
                        icon: const Icon(Icons.sort),
                        label: const Text('Skill order'),
                      ),
                  ],
                ),
              if (items.isEmpty)
                const Padding(
                  padding: EdgeInsets.all(20),
                  child: Text('No skills in this profile yet.'),
                ),
              Expanded(
                child: ListView.builder(
                  itemCount: items.length,
                  itemBuilder: (_, index) {
                    final item = items[index];
                    return ListTile(
                      title: Text(item.name),
                      subtitle: item.group.isEmpty ? null : Text(item.group),
                      trailing: widget.writable
                          ? PopupMenuButton<String>(
                              tooltip: 'Edit ${item.name}',
                              onSelected: (action) => change(action, item),
                              itemBuilder: (_) => [
                                const PopupMenuItem(
                                  value: 'GROUP',
                                  child: Text('Change group'),
                                ),
                                if (widget.canRenameGroup &&
                                    item.group.isNotEmpty)
                                  const PopupMenuItem(
                                    value: 'RENAME_GROUP',
                                    child: Text('Rename group'),
                                  ),
                                const PopupMenuItem(
                                  value: 'REMOVE',
                                  child: Text('Remove skill'),
                                ),
                              ],
                            )
                          : null,
                    );
                  },
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }
}
