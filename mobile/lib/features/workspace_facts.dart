import 'package:flutter/material.dart';

import '../data/live_api.dart';

const _maxFacts = 50;
const _maxFactLength = 1000;

/// Read and edit facts for the current workspace scope.
///
/// The parent owns the server request and refreshes [data] after a mutation.
class FactsPanel extends StatefulWidget {
  const FactsPanel({
    super.key,
    required this.data,
    required this.writable,
    required this.destructive,
    required this.submit,
  });

  final Json data;
  final bool writable;
  final bool destructive;
  final ValueChanged<Json> submit;

  @override
  State<FactsPanel> createState() => _FactsPanelState();
}

class _FactsPanelState extends State<FactsPanel> {
  final _formKey = GlobalKey<FormState>();
  final _editorController = TextEditingController();
  String? _editingId;
  bool _adding = false;
  bool _confirmingShared = false;

  List<Json> get _items => List<Json>.from(widget.data['items'] as List);
  String get _applicationId => widget.data['applicationId'] as String;
  bool get _hasUndo => widget.data['undo'] as bool? ?? false;
  bool get _shared => _applicationId.isEmpty;
  bool get _canMutate => widget.writable && !_confirmingShared;

  @override
  void didUpdateWidget(covariant FactsPanel oldWidget) {
    super.didUpdateWidget(oldWidget);

    final oldApplicationId = oldWidget.data['applicationId'] as String;
    if (oldApplicationId != _applicationId) {
      _editingId = null;
      _adding = false;
      _editorController.clear();
      return;
    }

    final editingId = _editingId;
    if (editingId == null) return;

    final oldItem = _findItem(oldWidget.data, editingId);
    final newItem = _findItem(widget.data, editingId);
    if (newItem == null) {
      _editingId = null;
    } else if (oldItem?['text'] != newItem['text']) {
      _editorController.value = TextEditingValue(
        text: newItem['text'] as String,
        selection: TextSelection.collapsed(
          offset: (newItem['text'] as String).length,
        ),
      );
    }
  }

  @override
  void dispose() {
    _editorController.dispose();
    super.dispose();
  }

  Json? _findItem(Json source, String id) {
    final rows = source['items'] as List;
    for (final value in rows) {
      final item = value as Json;
      if (item['id'] == id) return item;
    }
    return null;
  }

  void _startAdding() {
    if (!_canMutate || _items.length >= _maxFacts) return;
    setState(() {
      _editingId = null;
      _adding = true;
      _editorController.clear();
    });
  }

  void _startEditing(Json item) {
    if (!_canMutate) return;
    final text = item['text'] as String;
    setState(() {
      _adding = false;
      _editingId = item['id'] as String;
      _editorController.value = TextEditingValue(
        text: text,
        selection: TextSelection.collapsed(offset: text.length),
      );
    });
  }

  void _cancelEditing() {
    setState(() {
      _adding = false;
      _editingId = null;
      _editorController.clear();
      _formKey.currentState?.reset();
    });
  }

  String? _validateText(String? value) {
    if ((value ?? '').length > _maxFactLength) {
      return 'Keep each fact to 1,000 UTF-16 code units or fewer.';
    }
    return null;
  }

  Future<bool> _dispatch(Json action) async {
    if (!_canMutate) return false;

    final applicationId = _applicationId;
    if (applicationId.isEmpty) {
      setState(() => _confirmingShared = true);
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: const Text('Change shared facts?'),
          content: const Text(
            'These facts are shared across all profiles. This change will '
            'affect every profile.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.of(context).pop(false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.of(context).pop(true),
              child: const Text('Continue'),
            ),
          ],
        ),
      );
      if (!mounted) return false;
      setState(() => _confirmingShared = false);
      if (confirmed != true ||
          !widget.writable ||
          applicationId != _applicationId) {
        return false;
      }
      widget.submit({...action, 'confirmShared': true});
      return true;
    }

    widget.submit(action);
    return true;
  }

  Future<void> _saveEditor() async {
    if (!_canMutate || !(_formKey.currentState?.validate() ?? false)) return;

    final id = _editingId;
    final action = _adding
        ? <String, dynamic>{'action': 'ADD', 'text': _editorController.text}
        : <String, dynamic>{
            'action': 'EDIT',
            'id': id,
            'text': _editorController.text,
          };
    if (id == null && !_adding) return;

    final submitted = await _dispatch(action);
    if (submitted && mounted) _cancelEditing();
  }

  @override
  Widget build(BuildContext context) {
    final items = _items;
    final canAdd = items.length < _maxFacts;
    final showingAddEditor = _adding && canAdd;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Facts', style: Theme.of(context).textTheme.titleMedium),
        const SizedBox(height: 8),
        if (_shared) ...[
          Semantics(
            container: true,
            child: Text(
              'Shared across all profiles. Changes require confirmation.',
              style: Theme.of(context).textTheme.bodySmall,
            ),
          ),
          const SizedBox(height: 8),
        ],
        if (items.isEmpty && !showingAddEditor) const Text('No facts yet.'),
        for (var index = 0; index < items.length; index++) ...[
          if (index > 0) const SizedBox(height: 8),
          _buildItem(context, items[index], index),
        ],
        if (showingAddEditor) ...[
          if (items.isNotEmpty) const SizedBox(height: 8),
          _buildEditor(isNew: true),
        ],
        if (items.length >= _maxFacts) ...[
          const SizedBox(height: 8),
          const Text('You can keep up to 50 facts. Remove one to add another.'),
        ],
        const SizedBox(height: 12),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            OutlinedButton.icon(
              key: const ValueKey('facts-add'),
              onPressed: _canMutate && canAdd && !_adding && _editingId == null
                  ? _startAdding
                  : null,
              icon: const Icon(Icons.add),
              label: const Text('Add a fact'),
            ),
            if (_hasUndo)
              TextButton.icon(
                key: const ValueKey('facts-undo'),
                onPressed: _canMutate
                    ? () async {
                        await _dispatch({'action': 'UNDO'});
                      }
                    : null,
                icon: const Icon(Icons.undo),
                label: const Text('Undo last removal'),
              ),
          ],
        ),
      ],
    );
  }

  Widget _buildItem(BuildContext context, Json item, int index) {
    final id = item['id'] as String;
    final text = item['text'] as String;
    final isEditing = id == _editingId;

    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        border: Border.all(color: Theme.of(context).colorScheme.outlineVariant),
        borderRadius: BorderRadius.circular(12),
      ),
      child: isEditing
          ? _buildEditor(isNew: false)
          : Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'Fact ${index + 1}',
                  style: Theme.of(context).textTheme.labelLarge,
                ),
                const SizedBox(height: 6),
                Text(text.isEmpty ? '—' : text),
                const SizedBox(height: 4),
                Wrap(
                  spacing: 4,
                  runSpacing: 0,
                  children: [
                    TextButton(
                      key: ValueKey('facts-edit-$id'),
                      onPressed: _canMutate ? () => _startEditing(item) : null,
                      child: const Text('Edit'),
                    ),
                    TextButton(
                      key: ValueKey('facts-remove-$id'),
                      onPressed: _canMutate
                          ? () async {
                              await _dispatch({'action': 'REMOVE', 'id': id});
                            }
                          : null,
                      child: const Text('Remove'),
                    ),
                  ],
                ),
              ],
            ),
    );
  }

  Widget _buildEditor({required bool isNew}) => Form(
    key: _formKey,
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        TextFormField(
          key: const ValueKey('facts-editor'),
          controller: _editorController,
          readOnly: !widget.writable,
          minLines: 1,
          maxLines: 5,
          keyboardType: TextInputType.multiline,
          textCapitalization: TextCapitalization.sentences,
          decoration: InputDecoration(
            labelText: isNew ? 'New fact' : 'Edit fact',
            hintText: 'Add a fact to remember',
            alignLabelWithHint: true,
            counterText: '${_editorController.text.length}/$_maxFactLength',
          ),
          validator: _validateText,
          onChanged: (_) => setState(() {}),
        ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            FilledButton(
              key: const ValueKey('facts-save'),
              onPressed: _canMutate
                  ? () async {
                      await _saveEditor();
                    }
                  : null,
              child: Text(isNew ? 'Add fact' : 'Save fact'),
            ),
            TextButton(
              key: const ValueKey('facts-cancel'),
              onPressed: _confirmingShared ? null : _cancelEditing,
              child: const Text('Cancel'),
            ),
          ],
        ),
      ],
    ),
  );
}
