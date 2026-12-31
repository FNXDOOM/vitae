import 'dart:async';

import 'package:flutter/material.dart';

import '../data/live_api.dart';

const customSectionFormats = <String, String>{
  'ENTRIES': 'Entries',
  'LINES': 'Lines',
  'INLINE': 'Inline',
};

const _customCountsAs = <String, String>{
  'EXTRA_ACTIVITIES': 'Extra activities',
  'EDUCATION': 'Education',
  'WORK_EXPERIENCE': 'Work experience',
};

String _knownValue(
  Object? value,
  Map<String, String> options,
  String fallback,
) => value is String && options.containsKey(value) ? value : fallback;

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

class CustomSectionForm extends StatefulWidget {
  const CustomSectionForm({
    super.key,
    required this.section,
    required this.writable,
    this.preview,
    this.draftOnly = false,
    this.sent = false,
  });

  final Json? section;
  final bool writable;
  final Future<FormatPreview> Function()? preview;
  final bool draftOnly;
  final bool sent;

  @override
  State<CustomSectionForm> createState() => _CustomSectionFormState();
}

class _CustomSectionFormState extends State<CustomSectionForm> {
  final _formKey = GlobalKey<FormState>();
  late final TextEditingController _titleController;
  late final String _initialTitle;
  late final String _initialFormat;
  late final String _initialCountsAs;
  late String _format;
  late String _countsAs;
  bool _allowPop = false;
  bool _confirmingExit = false;

  bool get _isNew => widget.section == null;

  bool get _hasChanges =>
      _titleController.text != _initialTitle ||
      _format != _initialFormat ||
      _countsAs != _initialCountsAs;

  @override
  void initState() {
    super.initState();
    _initialTitle = widget.section?['title']?.toString() ?? '';
    _initialFormat = _knownValue(
      widget.section?['format'],
      customSectionFormats,
      'ENTRIES',
    );
    _initialCountsAs = _knownValue(
      widget.section?['countsAs'],
      _customCountsAs,
      'EXTRA_ACTIVITIES',
    );
    _format = _initialFormat;
    _countsAs = _initialCountsAs;
    _titleController = TextEditingController(text: _initialTitle);
  }

  @override
  void dispose() {
    _titleController.dispose();
    super.dispose();
  }

  bool _checking = false;
  String? _problem;
  Future<void> _save() async {
    if (_checking ||
        _confirmingExit ||
        !widget.writable ||
        !_hasChanges ||
        !_formKey.currentState!.validate()) {
      return;
    }
    FormatPreview? checked;
    if (!_isNew && _format != _initialFormat) {
      final preview = widget.preview;
      if (preview == null) return;
      setState(() {
        _checking = true;
        _problem = null;
      });
      try {
        final result = await preview();
        if (!mounted) return;
        setState(() => _checking = false);
        final count = result.drafts;
        final confirmed = await showDialog<bool>(
          context: context,
          builder: (ctx) => AlertDialog(
            scrollable: true,
            title: Text('Switch to ${customSectionFormats[_format]}?'),
            content: Text(
              count == 0
                  ? 'No draft résumés need updating. Sent copies stay unchanged.'
                  : 'This updates $count draft ${count == 1 ? 'résumé' : 'résumés'}. It replaces edits to this section with visible profile items and clears its left-out parts. Previous text stays in version history. Sent copies stay unchanged.',
            ),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(ctx, false),
                child: const Text('Keep editing'),
              ),
              FilledButton(
                onPressed: () => Navigator.pop(ctx, true),
                child: const Text('Change format'),
              ),
            ],
          ),
        );
        if (!mounted || confirmed != true) return;
        checked = result;
      } catch (e) {
        if (mounted) {
          setState(() {
            _checking = false;
            _problem = e is LiveError
                ? e.message
                : 'Could not check the drafts. Try again.';
          });
        }
        return;
      }
    }
    if (widget.draftOnly) {
      final title = _titleController.text.trim();
      final item = await Navigator.push<Json>(
        context,
        MaterialPageRoute(
          builder: (_) => CustomItemForm(
            item: const {},
            format: _format,
            writable: true,
            draftTitle: title,
            sent: widget.sent,
          ),
        ),
      );
      if (mounted && item != null) {
        _pop({'title': title, 'format': _format, 'item': item});
      }
      return;
    }
    _pop({
      'title': _titleController.text.trim(),
      'format': _format,
      'countsAs': _countsAs,
      if (checked != null) ...{
        'confirmDrafts': true,
        'draftRevision': checked.draftRevision,
      },
    });
  }

  void _pop([Json? result]) {
    if (_allowPop) return;
    setState(() => _allowPop = true);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) Navigator.of(context).pop<Json>(result);
    });
  }

  Future<void> _handlePop(bool didPop) async {
    if (_checking ||
        didPop ||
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

  Widget _formatField() {
    if (!_isNew && widget.preview == null) {
      return InputDecorator(
        key: const ValueKey('custom-format'),
        decoration: const InputDecoration(labelText: 'How it looks on resumes'),
        child: Text(customSectionFormats[_format]!),
      );
    }
    return DropdownButtonFormField<String>(
      key: const ValueKey('custom-format'),
      initialValue: _format,
      isExpanded: true,
      decoration: const InputDecoration(labelText: 'How it looks on resumes'),
      items: [
        for (final option in customSectionFormats.entries)
          DropdownMenuItem(value: option.key, child: Text(option.value)),
      ],
      onChanged: widget.writable && !_checking
          ? (value) {
              if (value != null) setState(() => _format = value);
            }
          : null,
    );
  }

  Widget _countsAsField() => DropdownButtonFormField<String>(
    key: const ValueKey('custom-countsAs'),
    initialValue: _countsAs,
    isExpanded: true,
    decoration: const InputDecoration(labelText: 'Counts as'),
    items: [
      for (final option in _customCountsAs.entries)
        DropdownMenuItem(value: option.key, child: Text(option.value)),
    ],
    onChanged: widget.writable && !_checking
        ? (value) {
            if (value != null) setState(() => _countsAs = value);
          }
        : null,
  );

  @override
  Widget build(BuildContext context) => PopScope<Json>(
    canPop: !widget.writable || !_hasChanges || _allowPop,
    onPopInvokedWithResult: (didPop, _) => unawaited(_handlePop(didPop)),
    child: Scaffold(
      appBar: AppBar(title: Text(_isNew ? 'New section' : 'Custom section')),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(16),
          child: Form(
            key: _formKey,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                TextFormField(
                  key: const ValueKey('custom-title'),
                  controller: _titleController,
                  readOnly: !widget.writable || _checking,
                  decoration: const InputDecoration(labelText: 'Section name'),
                  onChanged: (_) => setState(() {}),
                  validator: (value) {
                    final title = (value ?? '').trim();
                    if (title.isEmpty) return 'Enter a section name.';
                    if (title.length > 100) {
                      return 'Maximum 100 characters';
                    }
                    return null;
                  },
                ),
                const SizedBox(height: 16),
                _formatField(),
                if (!_isNew && widget.preview == null) ...[
                  const SizedBox(height: 8),
                  const Text(
                    'Change the format in the web app. Switching formats updates drafts.',
                  ),
                ],
                const SizedBox(height: 16),
                if (widget.draftOnly)
                  const Text(
                    'This section and its first item will belong only to this application.',
                  )
                else
                  _countsAsField(),
                if (_checking) const LinearProgressIndicator(),
                if (_problem != null) Text(_problem!),
                if (widget.writable)
                  Align(
                    alignment: Alignment.centerRight,
                    child: Padding(
                      padding: const EdgeInsets.only(top: 16),
                      child: FilledButton(
                        onPressed: _hasChanges && !_checking ? _save : null,
                        child: Text(
                          widget.draftOnly ? 'Next: first item' : 'Save',
                        ),
                      ),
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

class CustomItemForm extends StatefulWidget {
  const CustomItemForm({
    super.key,
    this.draftTitle,
    this.appendToDraft = false,
    this.sent = false,
    required this.item,
    required this.format,
    required this.writable,
  });

  final Json item;
  final String? draftTitle;
  final bool appendToDraft;
  final bool sent;
  final String format;
  final bool writable;

  @override
  State<CustomItemForm> createState() => _CustomItemFormState();
}

class _CustomItemFormState extends State<CustomItemForm> {
  static const _dateFields = ['startYear', 'startMonth', 'endYear', 'endMonth'];

  final _formKey = GlobalKey<FormState>();
  late final List<String> _fields;
  late final List<String> _visibleDateFields;
  late final Map<String, TextEditingController> _controllers;
  bool _current = false;
  bool _onResumes = true;
  bool _allowPop = false;
  bool _confirmingExit = false;

  bool get _entries => widget.format == 'ENTRIES';
  bool get _lines => widget.format == 'LINES';
  bool get _initialCurrent => widget.item['current'] as bool? ?? false;
  bool get _initialOnResumes => widget.item['onResumes'] as bool? ?? true;

  bool get _hasChanges {
    for (final field in [..._fields, ..._visibleDateFields]) {
      if (_controllers[field]!.text != _initialValue(field)) return true;
    }
    return (_entries && _current != _initialCurrent) ||
        _onResumes != _initialOnResumes;
  }

  @override
  void initState() {
    super.initState();
    _fields = _entries
        ? const ['title', 'subtitle', 'details', 'link']
        : _lines
        ? const ['title', 'link']
        : const ['title'];
    _visibleDateFields = _entries ? _dateFields : const <String>[];
    _controllers = {
      for (final field in [..._fields, ..._visibleDateFields])
        field: TextEditingController(text: _initialValue(field)),
    };
    _current = _initialCurrent;
    _onResumes = _initialOnResumes;
  }

  String _initialValue(String field) => widget.item[field]?.toString() ?? '';

  @override
  void dispose() {
    for (final controller in _controllers.values) {
      controller.dispose();
    }
    super.dispose();
  }

  Widget _field(
    String field,
    String label,
    int maximum, {
    bool multiline = false,
  }) => Padding(
    padding: const EdgeInsets.only(bottom: 12),
    child: TextFormField(
      key: ValueKey('custom-$field'),
      controller: _controllers[field],
      readOnly: !widget.writable,
      keyboardType: multiline ? TextInputType.multiline : TextInputType.text,
      minLines: multiline ? 3 : 1,
      maxLines: multiline ? null : 1,
      decoration: InputDecoration(labelText: label),
      onChanged: (_) => setState(() {}),
      validator: (value) {
        if (widget.draftTitle != null &&
            field == 'title' &&
            (value ?? '').trim().isEmpty) {
          return widget.appendToDraft
              ? 'Enter an item.'
              : 'Enter the first item.';
        }
        return (value ?? '').length > maximum
            ? 'Maximum $maximum characters'
            : null;
      },
    ),
  );

  Widget _dateField(
    String field,
    String label,
    int minimum,
    int maximum, {
    bool disabled = false,
  }) => Expanded(
    child: TextFormField(
      key: ValueKey('custom-$field'),
      controller: _controllers[field],
      readOnly: !widget.writable || disabled,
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

  Future<void> _save() async {
    if (!widget.writable ||
        !_hasChanges ||
        !_formKey.currentState!.validate()) {
      return;
    }
    final result = <String, dynamic>{
      ...widget.item,
      for (final field in _fields) field: _controllers[field]!.text,
      for (final field in _visibleDateFields) field: _dateValue(field),
      if (_entries) 'current': _current,
      if (widget.draftTitle == null) 'onResumes': _onResumes,
    };
    if (widget.draftTitle != null) {
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          scrollable: true,
          title: Text(
            widget.appendToDraft
                ? 'Add to ${widget.draftTitle}?'
                : 'Create ${widget.draftTitle}?',
          ),
          content: Text(
            widget.sent
                ? 'This changes the saved copy only. Hidden sections stay hidden. Your shared profile and delivery settings stay unchanged. Nothing will be resent.'
                : '${widget.appendToDraft ? 'The section will be visible on this résumé. ' : ''}This application will use its own profile copy. Later profile changes won’t update it automatically. Your shared profile stays unchanged.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('Keep editing'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: Text(widget.appendToDraft ? 'Add item' : 'Create section'),
            ),
          ],
        ),
      );
      if (!mounted || confirmed != true) return;
    }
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
        title: Text(
          widget.draftTitle == null
              ? 'Custom item'
              : widget.appendToDraft
              ? 'New item: ${widget.draftTitle}'
              : 'First item: ${widget.draftTitle}',
        ),
      ),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(16),
          child: Form(
            key: _formKey,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (_entries) ...[
                  _field('title', 'Title', 3000),
                  _field('subtitle', 'Where or with whom', 300),
                  Row(
                    children: [
                      _dateField('startYear', 'Start year', 1900, 2100),
                      const SizedBox(width: 12),
                      _dateField('startMonth', 'Start month', 1, 12),
                    ],
                  ),
                  Row(
                    children: [
                      _dateField(
                        'endYear',
                        'End year',
                        1900,
                        2100,
                        disabled: _current,
                      ),
                      const SizedBox(width: 12),
                      _dateField(
                        'endMonth',
                        'End month',
                        1,
                        12,
                        disabled: _current,
                      ),
                    ],
                  ),
                  SwitchListTile(
                    key: const ValueKey('custom-current'),
                    contentPadding: EdgeInsets.zero,
                    title: const Text('Still going'),
                    value: _current,
                    onChanged: widget.writable
                        ? (value) => setState(() => _current = value)
                        : null,
                  ),
                  _field('details', 'Details', 10000, multiline: true),
                  _field('link', 'Link', 500),
                ] else if (_lines) ...[
                  _field(
                    'title',
                    'Text',
                    widget.draftTitle == null ? 3000 : 10000,
                    multiline: true,
                  ),
                  _field('link', 'Link', 500),
                ] else
                  _field(
                    'title',
                    'Item',
                    widget.draftTitle == null ? 3000 : 10000,
                  ),
                if (widget.draftTitle == null)
                  SwitchListTile(
                    key: const ValueKey('custom-onResumes'),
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
                      child: Text(
                        widget.draftTitle == null
                            ? 'Save'
                            : widget.appendToDraft
                            ? 'Review item'
                            : 'Review section',
                      ),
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
