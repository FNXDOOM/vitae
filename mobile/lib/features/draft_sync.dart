import 'package:flutter/material.dart';
import '../data/live_api.dart';

Future<List<String>?> chooseEntrySkills(
  BuildContext context,
  DraftEntryChoice choice, {
  List<String>? initial,
  bool embedded = false,
  bool sent = false,
}) {
  final fields = choice.fields!;
  final names = {
    for (final item in (fields['options'] as List).cast<Json>())
      item['key'] as String: item['name'] as String,
  };
  final original = initial ?? (fields['selected'] as List).cast<String>();
  final selected = [...original];
  return showDialog<List<String>>(
    context: context,
    builder: (ctx) => StatefulBuilder(
      builder: (ctx, update) {
        final changed =
            original.length != selected.length ||
            selected.asMap().entries.any((e) => original[e.key] != e.value);
        return AlertDialog(
          scrollable: true,
          title: Text(choice.name),
          content: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Text(
                'Select skills in display order. Clear all to hide this line. This changes only this résumé’s layout.',
              ),
              if (sent)
                const Text(
                  'The saved copy keeps its overall skill visibility setting. Nothing will be resent.',
                ),
              for (final id in [
                ...selected,
                ...names.keys.where((id) => !selected.contains(id)),
              ])
                Row(
                  key: ValueKey(id),
                  children: [
                    Expanded(
                      child: CheckboxListTile(
                        contentPadding: EdgeInsets.zero,
                        title: Text(names[id]!),
                        value: selected.contains(id),
                        onChanged: (on) => update(() {
                          if (on == true) {
                            selected.add(id);
                          } else {
                            selected.remove(id);
                          }
                        }),
                      ),
                    ),
                    if (selected.indexOf(id) > 0)
                      IconButton(
                        tooltip: 'Move ${names[id]} up',
                        icon: const Icon(Icons.arrow_upward),
                        onPressed: () => update(() {
                          final i = selected.indexOf(id);
                          selected.removeAt(i);
                          selected.insert(i - 1, id);
                        }),
                      ),
                  ],
                ),
              TextButton(
                onPressed: () => update(() {
                  selected
                    ..clear()
                    ..addAll(names.keys);
                }),
                child: const Text('Use entry order'),
              ),
              TextButton(
                onPressed: () => update(selected.clear),
                child: const Text('Hide all skills'),
              ),
            ],
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: changed ? () => Navigator.pop(ctx, selected) : null,
              child: Text(embedded ? 'Use selection' : 'Save skills'),
            ),
          ],
        );
      },
    ),
  );
}

Future<List<String>?> reviewProfileSync(
  BuildContext context,
  List<DraftEntryChoice> choices, {
  bool sent = false,
}) {
  final take = <String>{};
  final automatic = choices.where((c) => c.mode != 'TAKE');
  final manual = choices.where((c) => c.mode == 'TAKE');
  return showDialog<List<String>>(
    context: context,
    builder: (ctx) => StatefulBuilder(
      builder: (ctx, update) => AlertDialog(
        scrollable: true,
        title: const Text('Sync résumé from profile?'),
        content: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (choices.isEmpty)
              const Text('This résumé is up to date.')
            else if (sent)
              const Text(
                'This updates the saved copy and future exports. Tailored wording, omissions, references and delivery settings stay in place. Nothing will be resent.',
              )
            else
              const Text(
                'Only this application changes. Tailored wording and omissions stay in place.',
              ),
            for (final c in automatic)
              ListTile(
                contentPadding: EdgeInsets.zero,
                title: Text(c.name),
                subtitle: c.detail.isEmpty ? null : Text(c.detail),
              ),
            if (manual.isNotEmpty)
              const Text(
                'Select manual edits to replace with profile details. Leave unchecked to keep your changes.',
              ),
            for (final c in manual)
              CheckboxListTile(
                contentPadding: EdgeInsets.zero,
                title: Text(c.name),
                subtitle: Text(c.detail),
                value: take.contains(c.key),
                onChanged: (on) => update(() {
                  if (on == true) {
                    take.add(c.key);
                  } else {
                    take.remove(c.key);
                  }
                }),
              ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: Text(choices.isEmpty ? 'Close' : 'Cancel'),
          ),
          if (choices.isNotEmpty)
            FilledButton(
              onPressed: automatic.isNotEmpty || take.isNotEmpty
                  ? () => Navigator.pop(ctx, take.toList())
                  : null,
              child: const Text('Apply sync'),
            ),
        ],
      ),
    ),
  );
}
