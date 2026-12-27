import 'package:flutter/material.dart';

import '../data/live_api.dart';

class ProfileDialog extends StatefulWidget {
  const ProfileDialog({
    super.key,
    required this.action,
    required this.currentName,
    required this.applications,
    required this.searches,
    required this.fallbackName,
  }) : assert(
         action == 'CREATE' ||
             action == 'COPY' ||
             action == 'RENAME' ||
             action == 'DELETE' ||
             action == 'TRANSLATE',
       );

  final String action;
  final String currentName;
  final int applications;
  final int searches;
  final String fallbackName;

  @override
  State<ProfileDialog> createState() => _ProfileDialogState();
}

class _ProfileDialogState extends State<ProfileDialog> {
  final _formKey = GlobalKey<FormState>();
  late final _nameController = TextEditingController(
    text: widget.action == 'RENAME' ? widget.currentName : '',
  );
  final _languageController = TextEditingController();
  String? _fromLevel;
  String? _toLevel;
  bool _deleteConfirmed = false;

  bool get _isCreate => widget.action == 'CREATE';
  bool get _isCopy => widget.action == 'COPY';
  bool get _isDelete => widget.action == 'DELETE';
  bool get _isTranslate => widget.action == 'TRANSLATE';

  @override
  void dispose() {
    _nameController.dispose();
    _languageController.dispose();
    super.dispose();
  }

  String get _title => switch (widget.action) {
    'CREATE' => 'Create profile',
    'COPY' => 'Copy profile',
    'RENAME' => 'Rename profile',
    'DELETE' => 'Delete profile',
    'TRANSLATE' => 'Translate profile',
    _ => 'Profile',
  };

  void _confirm() {
    if (_isDelete) {
      if (!_deleteConfirmed) return;
      Navigator.of(
        context,
      ).pop<Json>(const {'action': 'DELETE', 'confirm': true});
      return;
    }

    if (_formKey.currentState?.validate() != true) return;

    final command = <String, dynamic>{
      'action': widget.action,
      'name': _nameController.text.trim(),
      if (_isCreate) 'levels': {'from': _fromLevel, 'to': _toLevel},
      if (_isTranslate) 'language': _languageController.text.trim(),
    };
    Navigator.of(context).pop<Json>(command);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return AlertDialog(
      constraints: const BoxConstraints(maxWidth: 560),
      scrollable: true,
      title: Text(_title),
      content: _isDelete ? _deleteContent(theme) : _nameForm(theme),
      actions: [
        TextButton(
          key: const ValueKey('profile-dialog-cancel'),
          onPressed: () => Navigator.of(context).pop<Json>(),
          child: const Text('Cancel'),
        ),
        FilledButton(
          key: const ValueKey('profile-dialog-confirm'),
          onPressed: _isDelete && !_deleteConfirmed ? null : _confirm,
          child: Text(_title),
        ),
      ],
    );
  }

  Widget _nameForm(ThemeData theme) => Form(
    key: _formKey,
    child: Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (_isCopy) ...[
          Text(
            'Source profile: ${widget.currentName}',
            style: theme.textTheme.bodyMedium,
          ),
          const SizedBox(height: 12),
        ],
        TextFormField(
          key: const ValueKey('profile-dialog-name'),
          controller: _nameController,
          textCapitalization: TextCapitalization.words,
          textInputAction: TextInputAction.done,
          decoration: InputDecoration(
            labelText: _isCopy ? 'New profile name' : 'Profile name',
            helperText: 'Up to 60 characters. Some symbols count twice.',
            helperMaxLines: 2,
          ),
          validator: _validateName,
        ),
        if (_isCreate) ...[
          const SizedBox(height: 12),
          _levelField(
            key: const ValueKey('profile-dialog-from'),
            label: 'From level',
            value: _fromLevel,
            onChanged: (value) => setState(() => _fromLevel = value),
            errorText: 'Choose a starting level.',
          ),
          const SizedBox(height: 12),
          _levelField(
            key: const ValueKey('profile-dialog-to'),
            label: 'To level',
            value: _toLevel,
            onChanged: (value) => setState(() => _toLevel = value),
            errorText: 'Choose a target level.',
          ),
        ],
        if (_isTranslate) ...[
          const SizedBox(height: 12),
          TextFormField(
            key: const ValueKey('profile-dialog-language'),
            controller: _languageController,
            textInputAction: TextInputAction.done,
            decoration: const InputDecoration(
              labelText: 'Translate into',
              helperText:
                  'For example, Spanish or Japanese. Up to 40 characters.',
              helperMaxLines: 2,
            ),
            validator: _validateLanguage,
          ),
        ],
      ],
    ),
  );

  Widget _levelField({
    required Key key,
    required String label,
    required String? value,
    required ValueChanged<String?> onChanged,
    required String errorText,
  }) => DropdownButtonFormField<String>(
    key: key,
    initialValue: value,
    isExpanded: true,
    decoration: InputDecoration(labelText: label),
    items: [
      for (final level in profileLevels.entries)
        DropdownMenuItem<String>(
          value: level.key,
          child: Text(level.value, overflow: TextOverflow.ellipsis),
        ),
    ],
    validator: (selected) => selected == null ? errorText : null,
    onChanged: onChanged,
  );

  Widget _deleteContent(ThemeData theme) => Column(
    mainAxisSize: MainAxisSize.min,
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      Text(
        'Deleting “${widget.currentName}” is permanent.',
        style: theme.textTheme.bodyLarge,
      ),
      const SizedBox(height: 12),
      Text(
        'Profile sections, settings, and posting scores will be permanently '
        'removed.',
      ),
      const SizedBox(height: 8),
      Text(
        '${widget.searches} ${widget.searches == 1 ? 'agent search' : 'agent searches'} will be reassigned to '
        '“${widget.fallbackName}”.',
      ),
      const SizedBox(height: 8),
      Text(
        widget.applications == 1
            ? '1 application and its documents will be retained.'
            : '${widget.applications} applications and their documents will be retained.',
      ),
      const SizedBox(height: 12),
      CheckboxListTile(
        key: const ValueKey('profile-dialog-delete-confirmation'),
        contentPadding: EdgeInsets.zero,
        controlAffinity: ListTileControlAffinity.leading,
        value: _deleteConfirmed,
        onChanged: (value) => setState(() => _deleteConfirmed = value ?? false),
        title: const Text('I understand this action cannot be undone.'),
      ),
    ],
  );

  String? _validateLanguage(String? value) {
    final language = value?.trim() ?? '';
    if (language.isEmpty) return 'Enter a language.';
    if (language.contains('\u0000')) return 'Remove the invalid character.';
    if (language.length > 40) return 'Shorten the language name.';
    return null;
  }

  String? _validateName(String? value) {
    final name = value?.trim() ?? '';
    if (name.isEmpty) return 'Enter a profile name.';
    if (name.contains('\u0000')) return 'Remove the invalid character.';
    if (name.length > 60) return 'Shorten the profile name.';
    return null;
  }
}
