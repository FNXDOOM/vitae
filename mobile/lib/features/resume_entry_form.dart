import 'dart:async';

import 'package:flutter/material.dart';

import '../data/live_api.dart';

class ResumeEntryForm extends StatefulWidget {
  const ResumeEntryForm({
    super.key,
    required this.certification,
    required this.entry,
    required this.writable,
  });

  final bool certification;
  final Json entry;
  final bool writable;

  @override
  State<ResumeEntryForm> createState() => _ResumeEntryFormState();
}

class _ResumeEntryFormState extends State<ResumeEntryForm> {
  static const _certificationDateFields = [
    'year',
    'month',
    'expiryYear',
    'expiryMonth',
  ];

  final _formKey = GlobalKey<FormState>();
  late final List<String> _fields;
  late final List<String> _dateFields;
  late final Map<String, TextEditingController> _controllers;
  bool _onResumes = false;
  bool _allowPop = false;
  bool _confirmingExit = false;

  bool get _initialOnResumes => widget.entry['onResumes'] as bool? ?? false;

  bool get _hasChanges {
    for (final field in [..._fields, ..._dateFields]) {
      if (_controllers[field]!.text != _initialValue(field)) return true;
    }
    return _onResumes != _initialOnResumes;
  }

  @override
  void initState() {
    super.initState();
    _fields = widget.certification
        ? const ['name', 'issuer', 'credentialId', 'link']
        : const ['citation', 'link'];
    _dateFields = widget.certification
        ? _certificationDateFields
        : const <String>[];
    _controllers = {
      for (final field in [..._fields, ..._dateFields])
        field: TextEditingController(text: _initialValue(field)),
    };
    _onResumes = _initialOnResumes;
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
      'onResumes': _onResumes,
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
      appBar: AppBar(
        title: Text(widget.certification ? 'Certification' : 'Publication'),
      ),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(16),
          child: Form(
            key: _formKey,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (widget.certification) ...[
                  _field('name', 'Name', 300),
                  _field('issuer', 'Issuer', 200),
                  _field('credentialId', 'Credential ID', 200),
                  _field('link', 'Link', 500),
                  Row(
                    children: [
                      _dateField('year', 'Year', 1900, 2100),
                      const SizedBox(width: 12),
                      _dateField('month', 'Month', 1, 12),
                    ],
                  ),
                  Row(
                    children: [
                      _dateField('expiryYear', 'Expiry year', 1900, 2100),
                      const SizedBox(width: 12),
                      _dateField('expiryMonth', 'Expiry month', 1, 12),
                    ],
                  ),
                ] else ...[
                  _field('citation', 'Citation', 3000, multiline: true),
                  _field('link', 'Link', 500),
                ],
                SwitchListTile(
                  key: const ValueKey('entry-onResumes'),
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Show on resumes'),
                  value: _onResumes,
                  onChanged: widget.writable
                      ? (value) => setState(() => _onResumes = value)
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
