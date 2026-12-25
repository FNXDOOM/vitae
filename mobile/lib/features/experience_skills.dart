import 'package:flutter/material.dart';

import '../data/live_api.dart';

/// The caller binds the selected action to the revision and displayed links.
class EntrySkillsDialog extends StatefulWidget {
  const EntrySkillsDialog({
    super.key,
    required this.title,
    required this.skills,
    required this.skillIds,
  });
  final String title;
  final Map<String, String> skills;
  final List<String> skillIds;

  @override
  State<EntrySkillsDialog> createState() => _EntrySkillsState();
}

class _EntrySkillsState extends State<EntrySkillsDialog> {
  String search = '';
  @override
  Widget build(BuildContext context) {
    final linked = widget.skillIds.toSet();
    final name = search.trim();
    final choices = widget.skills.entries
        .where((item) => item.value.toLowerCase().contains(name.toLowerCase()))
        .toList();
    final canAdd =
        name.isNotEmpty &&
        name.length <= 100 &&
        !choices.any((item) => item.value.toLowerCase() == name.toLowerCase());
    void select(Json change) => Navigator.pop(context, change);
    return AlertDialog(
      title: Text(widget.title),
      content: SizedBox(
        width: 400,
        height: 340,
        child: Column(
          children: [
            TextField(
              decoration: const InputDecoration(
                labelText: 'Find or add a skill',
              ),
              onChanged: (text) => setState(() => search = text),
            ),
            if (canAdd)
              TextButton.icon(
                icon: const Icon(Icons.add),
                label: const Text('Add and link skill'),
                onPressed: () => select({'action': 'ATTACH', 'name': name}),
              ),
            Expanded(
              child: ListView.builder(
                itemCount: choices.length,
                itemBuilder: (context, index) {
                  final item = choices[index];
                  return CheckboxListTile(
                    contentPadding: EdgeInsets.zero,
                    title: Text(item.value),
                    value: linked.contains(item.key),
                    onChanged: (attached) => select({
                      'action': 'LINK',
                      'skillId': item.key,
                      'attached': attached,
                    }),
                  );
                },
              ),
            ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
      ],
    );
  }
}
