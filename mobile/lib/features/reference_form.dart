import 'dart:async';

import 'package:flutter/material.dart';

import '../data/live_api.dart';

class ReferenceForm extends StatefulWidget {
  const ReferenceForm({super.key, required this.entry, required this.writable});

  final Json entry;
  final bool writable;

  @override
  State<ReferenceForm> createState() => _ReferenceFormState();
}

class _ReferenceFormState extends State<ReferenceForm> {
  static final _fields = referenceFieldLimits.keys;

  final _formKey = GlobalKey<FormState>();
  late final Map<String, TextEditingController> _controllers;
  bool _allowPop = false;
  bool _confirmingExit = false;

  bool get _hasChanges =>
      _fields.any((field) => _controllers[field]!.text != _initialValue(field));

  @override
  void initState() {
    super.initState();
    _controllers = {
      for (final field in _fields)
        field: TextEditingController(text: _initialValue(field)),
    };
  }

  String _initialValue(String field) => widget.entry[field]?.toString() ?? '';

  @override
  void dispose() {
    for (final controller in _controllers.values) {
      controller.dispose();
    }
    super.dispose();
  }

  Widget _field(String field, String label, {TextInputType? keyboardType}) {
    final maximum = referenceFieldLimits[field]!;
    return Padding(
      padding: const EdgeInsets.only(bottom: 12),
      child: TextFormField(
        key: ValueKey('reference-$field'),
        controller: _controllers[field],
        readOnly: !widget.writable,
        keyboardType: keyboardType,
        decoration: InputDecoration(labelText: label),
        onChanged: (_) => setState(() {}),
        validator: (value) => (value ?? '').length > maximum
            ? 'Maximum $maximum characters'
            : null,
      ),
    );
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
      appBar: AppBar(title: const Text('Reference')),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(16),
          child: Form(
            key: _formKey,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                _field('name', 'Name'),
                _field('relation', 'How you know them'),
                _field('company', 'Company'),
                _field(
                  'email',
                  'Email',
                  keyboardType: TextInputType.emailAddress,
                ),
                _field('phone', 'Phone', keyboardType: TextInputType.phone),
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
