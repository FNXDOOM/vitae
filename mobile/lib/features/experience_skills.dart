import 'package:flutter/material.dart';

import '../data/live_api.dart';

/// Each choice makes one revision-checked change against the displayed links.
class ExperienceSkillsDialog extends StatefulWidget {
  const ExperienceSkillsDialog({super.key, required this.details});
  final ExperienceDetails details;

  @override
  State<ExperienceSkillsDialog> createState() => _ExperienceSkillsState();
}

class _ExperienceSkillsState extends State<ExperienceSkillsDialog> {
  String search = '';
  @override
  Widget build(BuildContext context) {
    final details = widget.details;
    final linked = details.skillIds.toSet();
    final name = search.trim();
    final choices = details.skills.entries
        .where((item) => item.value.toLowerCase().contains(name.toLowerCase()))
        .toList();
    final canAdd =
        name.isNotEmpty &&
        name.length <= 100 &&
        !choices.any((item) => item.value.toLowerCase() == name.toLowerCase());
    void select(Json change) => Navigator.pop(context, {
      ...change,
      'id': details.entry.id,
      'revision': details.entry.revision,
      'skillIds': details.skillIds,
    });
    return AlertDialog(
      title: const Text('Role skills'),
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
