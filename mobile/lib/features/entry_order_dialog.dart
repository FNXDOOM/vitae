import 'package:flutter/material.dart';

class EntryOrderControls extends StatelessWidget {
  const EntryOrderControls({
    super.key,
    required this.manual,
    required this.canChange,
    required this.onChange,
  });

  final bool manual, canChange;
  final VoidCallback? onChange;

  @override
  Widget build(BuildContext context) => Wrap(
    alignment: WrapAlignment.spaceBetween,
    crossAxisAlignment: WrapCrossAlignment.center,
    spacing: 8,
    children: [
      Text(manual ? 'Manual order' : 'Newest start date first'),
      if (canChange)
        TextButton(onPressed: onChange, child: const Text('Change order')),
    ],
  );
}

class EntryOrderDialog extends StatefulWidget {
  const EntryOrderDialog({
    super.key,
    required this.labels,
    required this.manual,
  });

  /// Entry ids mapped to their labels, in the currently displayed order.
  final Map<String, String> labels;
  final bool manual;

  @override
  State<EntryOrderDialog> createState() => _EntryOrderDialogState();
}

class _EntryOrderDialogState extends State<EntryOrderDialog> {
  late final List<String> _ids;
  late bool _manual;

  @override
  void initState() {
    super.initState();
    _ids = widget.labels.keys.toList();
    _manual = widget.manual;
  }

  void _move(int index, int offset) {
    final target = index + offset;
    if (target < 0 || target >= _ids.length) return;

    setState(() {
      final id = _ids.removeAt(index);
      _ids.insert(target, id);
      _manual = true;
    });
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);

    return AlertDialog(
      constraints: const BoxConstraints(maxWidth: 560),
      scrollable: true,
      title: const Text('Entry order'),
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            'Move entries to set a manual order. Date order shows the newest start date first and undated entries last.',
            style: theme.textTheme.bodyMedium,
          ),
          const SizedBox(height: 12),
          if (_ids.isEmpty)
            const Padding(
              padding: EdgeInsets.symmetric(vertical: 16),
              child: Text('No entries to arrange.'),
            )
          else
            for (var index = 0; index < _ids.length; index++) _entryTile(index),
        ],
      ),
      actions: [
        TextButton(
          key: const ValueKey('entry-order-cancel'),
          onPressed: () => Navigator.of(context).pop<List<String>>(),
          child: const Text('Cancel'),
        ),
        if (_manual)
          TextButton(
            key: const ValueKey('entry-order-sort-by-date'),
            onPressed: () =>
                Navigator.of(context).pop<List<String>>(const <String>[]),
            child: const Text('Sort by date'),
          ),
        FilledButton(
          key: const ValueKey('entry-order-save'),
          onPressed: _ids.isEmpty
              ? null
              : () => Navigator.of(
                  context,
                ).pop<List<String>>(List<String>.of(_ids)),
          child: const Text('Save order'),
        ),
      ],
    );
  }

  Widget _entryTile(int index) {
    final id = _ids[index];
    final label = widget.labels[id]!;

    return ListTile(
      key: ValueKey<String>('entry-order-item-$id'),
      contentPadding: EdgeInsets.zero,
      title: Text(label),
      trailing: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          IconButton(
            key: ValueKey<String>('entry-order-move-up-$id'),
            tooltip: 'Move $label up',
            onPressed: index == 0 ? null : () => _move(index, -1),
            icon: const Icon(Icons.arrow_upward),
          ),
          IconButton(
            key: ValueKey<String>('entry-order-move-down-$id'),
            tooltip: 'Move $label down',
            onPressed: index == _ids.length - 1 ? null : () => _move(index, 1),
            icon: const Icon(Icons.arrow_downward),
          ),
        ],
      ),
    );
  }
}
