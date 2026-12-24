import 'package:flutter/material.dart';

import '../data/live_api.dart';

class SkillOrderScreen extends StatefulWidget {
  const SkillOrderScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.name,
  });
  final LiveApi api;
  final Device device;
  final String profile, name;

  @override
  State<SkillOrderScreen> createState() => _SkillOrderState();
}

class _SkillOrderState extends State<SkillOrderScreen> {
  SkillOrder? snapshot;
  List<int> positions = [];
  String order = 'relevance';
  String? error;
  bool busy = false;

  @override
  void initState() {
    super.initState();
    load();
  }

  Future<void> load() async {
    if (busy) return;
    setState(() {
      busy = true;
      error = null;
    });
    try {
      final result = await widget.api.skillOrder(widget.device, widget.profile);
      if (!mounted) return;
      setState(() {
        snapshot = result;
        order = result.order;
        positions = List.generate(result.list.items.length, (i) => i);
      });
    } catch (_) {
      if (mounted) setState(() => error = 'Could not load the saved order.');
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  bool get moved => positions.asMap().entries.any((e) => e.key != e.value);

  void move(int from, int to) {
    if (busy || error != null || from == to) return;
    setState(() {
      positions.insert(to, positions.removeAt(from));
      order = 'manual';
    });
  }

  Future<void> save() async {
    final current = snapshot;
    if (busy || error != null || current == null) return;
    setState(() => busy = true);
    try {
      await widget.api.saveSkillOrder(
        widget.device,
        widget.profile,
        current.list.revision,
        order,
        moved ? List.of(positions) : null,
      );
      if (mounted) Navigator.pop(context);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        error = e is LiveError && e.status == 409
            ? 'Skills changed elsewhere. Reload before editing again.'
            : 'Save unconfirmed. Reload to check the saved order.';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final current = snapshot;
    final changed = current != null && (order != current.order || moved);
    return PopScope<void>(
      canPop: !busy || current == null,
      child: Scaffold(
        appBar: AppBar(
          title: Text('Skill order · ${widget.name}'),
          actions: [
            TextButton(
              onPressed: changed && !busy && error == null ? save : null,
              child: const Text('Save'),
            ),
          ],
        ),
        body: SafeArea(
          child: Column(
            children: [
              if (busy) const LinearProgressIndicator(),
              if (error != null)
                Padding(
                  padding: const EdgeInsets.all(12),
                  child: Column(
                    children: [
                      Text(error!),
                      TextButton(
                        onPressed: load,
                        child: const Text('Reload saved order'),
                      ),
                    ],
                  ),
                )
              else if (current != null)
                Expanded(
                  child: ReorderableListView.builder(
                    buildDefaultDragHandles: false,
                    header: SwitchListTile(
                      title: const Text('Most relevant first'),
                      subtitle: Text(
                        moved
                            ? 'Turning this on discards unsaved moves. Your saved profile order stays the same.'
                            : 'Tailored resumes can rank skills for each job. Moving a skill selects manual order.',
                      ),
                      value: order == 'relevance',
                      onChanged: busy
                          ? null
                          : (value) => setState(() {
                              order = value ? 'relevance' : 'manual';
                              if (value) {
                                positions = List.generate(
                                  positions.length,
                                  (i) => i,
                                );
                              }
                            }),
                    ),
                    itemCount: positions.length,
                    onReorderItem: move,
                    itemBuilder: (context, index) {
                      final original = positions[index];
                      final item = current.list.items[original];
                      return ListTile(
                        key: ValueKey(original),
                        leading: ReorderableDragStartListener(
                          index: index,
                          enabled: !busy,
                          child: const SizedBox(
                            width: 40,
                            height: 48,
                            child: Icon(Icons.drag_handle),
                          ),
                        ),
                        title: Text(item.name),
                        subtitle: item.group.isEmpty ? null : Text(item.group),
                        trailing: positions.length < 2
                            ? null
                            : PopupMenuButton<int>(
                                enabled: !busy,
                                tooltip: 'Move ${item.name}',
                                onSelected: (to) => move(index, to),
                                itemBuilder: (_) => [
                                  if (index > 0)
                                    PopupMenuItem(
                                      value: index - 1,
                                      child: const Text('Move up'),
                                    ),
                                  if (index < positions.length - 1)
                                    PopupMenuItem(
                                      value: index + 1,
                                      child: const Text('Move down'),
                                    ),
                                  if (index > 1)
                                    const PopupMenuItem(
                                      value: 0,
                                      child: Text('Move to top'),
                                    ),
                                  if (index < positions.length - 2)
                                    PopupMenuItem(
                                      value: positions.length - 1,
                                      child: const Text('Move to bottom'),
                                    ),
                                ],
                              ),
                      );
                    },
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}
