import 'dart:async';

import 'package:flutter/material.dart';

import '../data/live_api.dart';

class ProfileEntryForm extends StatefulWidget {
  const ProfileEntryForm({
    super.key,
    required this.project,
    required this.entry,
    required this.writable,
  });

  final bool project;
  final Json entry;
  final bool writable;

  @override
  State<ProfileEntryForm> createState() => _ProfileEntryFormState();
}

class _ProfileEntryFormState extends State<ProfileEntryForm> {
  static const _dateFields = ['startYear', 'startMonth', 'endYear', 'endMonth'];

  final _formKey = GlobalKey<FormState>();
  late final List<String> _fields;
  late final Map<String, TextEditingController> _controllers;
  bool _current = false;
  bool _allowPop = false;
  bool _confirmingExit = false;

  bool get _initialCurrent => widget.entry['current'] as bool? ?? false;

  bool get _hasChanges {
    for (final field in [..._fields, ..._dateFields]) {
      if (_controllers[field]!.text != _initialValue(field)) return true;
    }
    return _current != _initialCurrent;
  }

  @override
  void initState() {
    super.initState();
    _fields = widget.project
        ? const ['name', 'link', 'bullets']
        : const ['degree', 'school', 'notes'];
    _controllers = {
      for (final field in [..._fields, ..._dateFields])
        field: TextEditingController(text: _initialValue(field)),
    };
    _current = _initialCurrent;
  }

  String _initialValue(String field) => widget.entry[field]?.toString() ?? '';

  @override
  void dispose() {
    for (final controller in _controllers.values) {
      controller.dispose();
    }
    super.dispose();
  }

  String? _dateError(String? value, int minimum, int maximum) {
    final text = value ?? '';
    if (text.isEmpty) return null;
    if (!RegExp(r'^\d+$').hasMatch(text)) return 'Enter a whole number.';
    final number = int.tryParse(text);
    if (number == null || number < minimum || number > maximum) {
      return 'Use a value from $minimum to $maximum.';
    }
    return null;
  }

  Widget _field(
    String field,
    String label,
    int maximum, {
    bool multiline = false,
  }) => Padding(
    padding: const EdgeInsets.only(bottom: 12),
    child: TextFormField(
      key: ValueKey('entry-$field'),
      controller: _controllers[field],
      readOnly: !widget.writable,
      minLines: multiline ? 3 : 1,
      maxLines: multiline ? null : 1,
      decoration: InputDecoration(labelText: label),
      onChanged: (_) => setState(() {}),
      validator: (value) =>
          (value ?? '').length > maximum ? 'Maximum $maximum characters' : null,
    ),
  );

  Widget _dateField(String field, String label, int minimum, int maximum) =>
      Expanded(
        child: TextFormField(
          key: ValueKey('entry-$field'),
          controller: _controllers[field],
          readOnly: !widget.writable,
          keyboardType: TextInputType.number,
          decoration: InputDecoration(labelText: label),
          onChanged: (_) => setState(() {}),
          validator: (value) => _dateError(value, minimum, maximum),
        ),
      );

  int? _dateValue(String field) {
    final value = _controllers[field]!.text;
    return value.isEmpty ? null : int.parse(value);
  }

  void _save() {
    if (!widget.writable ||
        !_hasChanges ||
        !_formKey.currentState!.validate()) {
      return;
    }

    final result = <String, dynamic>{
      ...widget.entry,
      for (final field in _fields) field: _controllers[field]!.text,
      for (final field in _dateFields) field: _dateValue(field),
      'current': _current,
    };
    _pop(result);
  }

  void _pop([Json? result]) {
    if (_allowPop) return;
    setState(() => _allowPop = true);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) Navigator.of(context).pop<Json>(result);
    });
  }

  Future<void> _handlePop(bool didPop) async {
    if (didPop ||
        !_hasChanges ||
        !widget.writable ||
        _allowPop ||
        _confirmingExit) {
      return;
    }
    _confirmingExit = true;
    final discard = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Discard changes?'),
        content: const Text('Your unsaved edits will be lost.'),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(false),
            child: const Text('Keep editing'),
          ),
          FilledButton(
            onPressed: () => Navigator.of(context).pop(true),
            child: const Text('Discard'),
          ),
        ],
      ),
    );
    _confirmingExit = false;
    if (discard == true && mounted) _pop();
  }

  @override
  Widget build(BuildContext context) => PopScope<Json>(
    canPop: !widget.writable || !_hasChanges || _allowPop,
    onPopInvokedWithResult: (didPop, _) => unawaited(_handlePop(didPop)),
    child: Scaffold(
      appBar: AppBar(title: Text(widget.project ? 'Project' : 'Education')),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(16),
          child: Form(
            key: _formKey,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (widget.project) ...[
                  _field('name', 'Name', 200),
                  _field('link', 'Link', 500),
                  _field('bullets', 'Bullets', 10000, multiline: true),
                ] else ...[
                  _field('degree', 'Degree', 200),
                  _field('school', 'School', 200),
                  _field('notes', 'Notes', 5000, multiline: true),
                ],
                Row(
                  children: [
                    _dateField('startYear', 'Start year', 1900, 2100),
                    const SizedBox(width: 12),
                    _dateField('startMonth', 'Start month', 1, 12),
                  ],
                ),
                Row(
                  children: [
                    _dateField('endYear', 'End year', 1900, 2100),
                    const SizedBox(width: 12),
                    _dateField('endMonth', 'End month', 1, 12),
                  ],
                ),
                SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Current'),
                  value: _current,
                  onChanged: widget.writable
                      ? (value) => setState(() => _current = value)
                      : null,
                ),
                if (widget.writable)
                  Align(
                    alignment: Alignment.centerRight,
                    child: FilledButton(
                      onPressed: _hasChanges ? _save : null,
                      child: const Text('Save'),
                    ),
                  ),
              ],
            ),
          ),
        ),
      ),
    ),
  );
}
