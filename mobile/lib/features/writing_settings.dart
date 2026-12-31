import 'package:flutter/material.dart';

import '../data/live_api.dart';

const _fieldKeys = [
  'aiTimeoutSeconds',
  'aiThinking',
  'creativity',
  'strict',
  'docLanguage',
  'paper',
  'dateFormat',
  'includeRefs',
  'entrySkills',
];

const _fieldLabels = {
  'aiTimeoutSeconds': 'Timeout, in seconds',
  'aiThinking': 'Thinking',
  'creativity': 'Creativity',
  'strict': 'Never invent experience',
  'docLanguage': 'Write documents in',
  'paper': 'Paper size',
  'dateFormat': 'Date format',
  'includeRefs': 'Include references',
  'entrySkills': "Show each entry's skills",
};

const _thinkingChoices = {'auto': 'Automatic', 'off': 'Off'};
const _creativityChoices = {
  'FAITHFUL': 'Faithful',
  'BALANCED': 'Balanced',
  'EXPRESSIVE': 'Expressive',
};
const _paperChoices = {'A4': 'A4', 'LETTER': 'US Letter'};
const _dateChoices = {
  'DAY_MONTH_YEAR': '27 September 2026',
  'MONTH_DAY_YEAR': 'September 27, 2026',
  'NUMERIC': '27-09-2026',
};

const _otherLanguage = '\u0000other';

String _displayValue(String key, String value) => switch (key) {
  'aiTimeoutSeconds' => value.isEmpty ? 'Default' : '$value seconds',
  'aiThinking' => _thinkingChoices[value] ?? value,
  'creativity' => _creativityChoices[value] ?? value,
  'docLanguage' => value.isEmpty ? "The posting's language" : value,
  'paper' => _paperChoices[value] ?? value,
  'dateFormat' => _dateChoices[value] ?? value,
  'strict' || 'includeRefs' || 'entrySkills' => value == 'true' ? 'On' : 'Off',
  _ => value,
};

bool _hasControl(String text) =>
    text.runes.any((rune) => rune < 0x20 || (rune >= 0x7f && rune <= 0x9f));

bool _validLanguage(String value) =>
    value.trim().isNotEmpty && value.length <= 60 && !_hasControl(value);

bool _validWritingValue(String key, String value) {
  switch (key) {
    case 'aiTimeoutSeconds':
      if (value.isEmpty) return true;
      final number = int.tryParse(value);
      return number != null &&
          number >= 5 &&
          number <= 3600 &&
          '$number' == value;
    case 'aiThinking':
      return _thinkingChoices.containsKey(value);
    case 'creativity':
      return _creativityChoices.containsKey(value);
    case 'strict':
    case 'includeRefs':
    case 'entrySkills':
      return value == 'true' || value == 'false';
    case 'docLanguage':
      return value.isEmpty || _validLanguage(value);
    case 'paper':
      return _paperChoices.containsKey(value);
    case 'dateFormat':
      return _dateChoices.containsKey(value);
    default:
      return false;
  }
}

class _WritingSettings {
  _WritingSettings(this.revision, this.languages, this.values);

  final String revision;
  final List<String> languages;
  final Map<String, String> values;

  static _WritingSettings fromJson(Json raw) {
    final revision = raw['revision'];
    final languagesRaw = raw['languages'];
    final valuesRaw = raw['values'];
    if (raw.length != 3 ||
        !raw.containsKey('revision') ||
        !raw.containsKey('languages') ||
        !raw.containsKey('values') ||
        revision is! String ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        languagesRaw is! List ||
        valuesRaw is! Map) {
      throw const FormatException('Invalid writing settings.');
    }
    final languages = <String>[];
    final seen = <String>{};
    for (final item in languagesRaw) {
      if (item is! String || !_validLanguage(item) || !seen.add(item)) {
        throw const FormatException('Invalid writing settings.');
      }
      languages.add(item);
    }
    if (languages.isEmpty ||
        valuesRaw.length != _fieldKeys.length ||
        !_fieldKeys.every(valuesRaw.containsKey)) {
      throw const FormatException('Invalid writing settings.');
    }
    final values = <String, String>{};
    for (final key in _fieldKeys) {
      final value = valuesRaw[key];
      if (value is! String || !_validWritingValue(key, value)) {
        throw const FormatException('Invalid writing settings.');
      }
      values[key] = value;
    }
    return _WritingSettings(
      revision,
      List.unmodifiable(languages),
      Map.unmodifiable(values),
    );
  }
}

typedef _Request = ({Json body, String key});

class WritingSettingsScreen extends StatefulWidget {
  const WritingSettingsScreen({
    super.key,
    required this.api,
    required this.device,
  });

  final LiveApi api;
  final Device device;

  @override
  State<WritingSettingsScreen> createState() => _WritingSettingsScreenState();
}

class _WritingSettingsScreenState extends State<WritingSettingsScreen> {
  final _edits = <String, String>{};
  final _timeout = TextEditingController();
  final _customLanguage = TextEditingController();
  _WritingSettings? _data;
  _Request? _pending;
  String? _problem;
  String? _notice;
  bool _busy = false;
  bool _stale = false;
  bool _addingCustom = false;

  bool get _editable =>
      widget.device.browser &&
      _data != null &&
      !_busy &&
      !_stale &&
      _pending == null;

  String? get _timeoutError {
    final text = _timeout.text.trim();
    if (text.isEmpty) return null;
    if (!_validWritingValue('aiTimeoutSeconds', text)) {
      return 'Enter a whole number from 5 to 3600, or leave empty for the default.';
    }
    return null;
  }

  String? get _customError {
    if (!_addingCustom) return null;
    final text = _customLanguage.text.trim();
    if (text.isEmpty) return null;
    if (text.length > 60) return 'Use 60 characters or fewer.';
    if (_hasControl(text)) return 'Remove line breaks or control characters.';
    return null;
  }

  bool get _customValid {
    if (!_addingCustom) return true;
    final text = _customLanguage.text.trim();
    return text.isNotEmpty && text.length <= 60 && !_hasControl(text);
  }

  bool get _formValid => _timeoutError == null && _customValid;

  @override
  void initState() {
    super.initState();
    if (widget.device.browser) {
      _load();
    } else {
      _problem =
          'Writing settings are available only in the signed-in web app.';
    }
  }

  @override
  void dispose() {
    _timeout.dispose();
    _customLanguage.dispose();
    super.dispose();
  }

  void _setEdit(String key, String value) {
    if (_data!.values[key] == value) {
      _edits.remove(key);
    } else {
      _edits[key] = value;
    }
  }

  void _change(String key, String value) {
    if (!_editable) return;
    setState(() {
      _notice = null;
      _setEdit(key, value);
    });
  }

  void _onTimeoutChanged() {
    if (!_editable) return;
    setState(() {
      _notice = null;
      final text = _timeout.text.trim();
      final number = int.tryParse(text);
      if (text.isEmpty) {
        _setEdit('aiTimeoutSeconds', '');
      } else if (number != null && number >= 5 && number <= 3600) {
        _setEdit('aiTimeoutSeconds', '$number');
      } else {
        _edits.remove('aiTimeoutSeconds');
      }
    });
  }

  void _onCustomLanguageChanged() {
    if (!_editable) return;
    setState(() {
      _notice = null;
      final text = _customLanguage.text.trim();
      if (text.isNotEmpty && text.length <= 60 && !_hasControl(text)) {
        _setEdit('docLanguage', text);
      } else {
        _edits.remove('docLanguage');
      }
    });
  }

  void _onLanguageChanged(String? value) {
    if (!_editable || value == null) return;
    setState(() {
      _notice = null;
      if (value == _otherLanguage) {
        _addingCustom = true;
        _customLanguage.clear();
        _edits.remove('docLanguage');
      } else {
        _addingCustom = false;
        _customLanguage.clear();
        _setEdit('docLanguage', value);
      }
    });
  }

  Future<void> _load({bool keepNotice = false}) async {
    if (_busy || _pending != null || !widget.device.browser) return;
    setState(() {
      _busy = true;
      _problem = null;
      if (!keepNotice) _notice = null;
    });
    try {
      final fresh = _WritingSettings.fromJson(
        await widget.api.writingSettings(widget.device),
      );
      if (!mounted) return;
      setState(() {
        _data = fresh;
        _stale = false;
        _edits.removeWhere((key, value) => fresh.values[key] == value);
        _timeout.text =
            _edits['aiTimeoutSeconds'] ?? fresh.values['aiTimeoutSeconds']!;
        _addingCustom = false;
        _customLanguage.clear();
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _problem = e is LiveError
            ? e.message
            : 'Could not load writing settings. Check the connection and try again.';
      });
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _reviewAndSave() async {
    final current = _data;
    if (!_editable || !_formValid || current == null || _edits.isEmpty) return;
    final changes = <String, String>{
      for (final key in _fieldKeys)
        if (_edits.containsKey(key)) key: _edits[key]!,
    };
    if (changes.isEmpty) return;
    final body = <String, dynamic>{
      'revision': current.revision,
      'confirm': true,
      'changes': changes,
    };
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: const Text('Review changes'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Text('These changes apply to all profiles.'),
            if (changes.containsKey('aiThinking'))
              const Text(
                'Changing thinking clears the last AI connection test.',
              ),
            const SizedBox(height: 12),
            for (final entry in changes.entries)
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: Text(
                  '${_fieldLabels[entry.key]}: '
                  '${_displayValue(entry.key, current.values[entry.key]!)} → '
                  '${_displayValue(entry.key, entry.value)}',
                  key: ValueKey('writing-review-${entry.key}'),
                ),
              ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Save for all profiles'),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        _busy ||
        _stale ||
        _pending != null ||
        _data?.revision != current.revision) {
      return;
    }
    final request = (body: body, key: draftKey());
    setState(() {
      _pending = request;
      _notice = null;
      _problem = null;
    });
    await _send(request);
  }

  Future<void> _send(_Request request) async {
    if (!widget.device.browser ||
        _busy ||
        _stale ||
        _pending == null ||
        _pending?.key != request.key) {
      return;
    }
    setState(() {
      _busy = true;
      _problem = null;
      _notice = null;
    });
    try {
      await widget.api.saveWritingSettings(
        widget.device,
        request.body,
        request.key,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        if (e is LiveError &&
            const {400, 401, 403, 404, 409, 413, 422}.contains(e.status)) {
          _pending = null;
          _stale = true;
          _problem = e.status == 409
              ? 'Writing settings changed elsewhere. Reload to review your changes.'
              : e.message;
        } else {
          _problem =
              'Save unconfirmed. Retry the same changes or reopen settings to check.';
        }
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      _busy = false;
      _pending = null;
      _stale = false;
      _edits.clear();
      _data = null;
      _notice = 'Writing settings saved for all profiles.';
    });
    await _load(keepNotice: true);
  }

  Future<void> _submit() async {
    final request = _pending;
    if (request != null) {
      await _send(request);
    } else {
      await _reviewAndSave();
    }
  }

  Future<void> _leave() async {
    if (_busy) return;
    final unconfirmed = _pending != null;
    final close = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(
          unconfirmed
              ? 'Leave without confirming?'
              : 'Discard writing settings changes?',
        ),
        content: unconfirmed
            ? const Text(
                'Your changes may have been saved. Check the settings before making another edit.',
              )
            : null,
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Stay'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: Text(unconfirmed ? 'Leave' : 'Discard'),
          ),
        ],
      ),
    );
    if (mounted && close == true) Navigator.pop(context);
  }

  Widget _choice({
    required _WritingSettings data,
    required bool editable,
    required String field,
    required String label,
    required Map<String, String> choices,
  }) {
    final original = data.values[field]!;
    final selected = _edits[field] ?? original;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 8),
      child: KeyedSubtree(
        key: ValueKey('writing-$field'),
        child: DropdownButtonFormField<String>(
          key: ValueKey(('writing-$field', data.revision, selected)),
          initialValue: selected,
          isExpanded: true,
          decoration: InputDecoration(
            labelText: label,
            helperText: _edits.containsKey(field)
                ? 'Saved: ${_displayValue(field, original)}'
                : null,
          ),
          items: [
            for (final option in choices.entries)
              DropdownMenuItem(
                value: option.key,
                child: Text(option.value, overflow: TextOverflow.ellipsis),
              ),
          ],
          onChanged: editable
              ? (value) {
                  if (value != null) _change(field, value);
                }
              : null,
        ),
      ),
    );
  }

  Widget _languageField(_WritingSettings data, bool editable) {
    final original = data.values['docLanguage']!;
    final selected = _edits['docLanguage'] ?? original;
    final value = _addingCustom ? _otherLanguage : selected;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          KeyedSubtree(
            key: const ValueKey('writing-docLanguage'),
            child: DropdownButtonFormField<String>(
              key: ValueKey((
                'writing-docLanguage',
                data.revision,
                value,
                _addingCustom,
              )),
              initialValue: value,
              isExpanded: true,
              decoration: InputDecoration(
                labelText: 'Write documents in',
                helperText: _edits.containsKey('docLanguage')
                    ? 'Saved: ${_displayValue('docLanguage', original)}'
                    : null,
              ),
              items: [
                const DropdownMenuItem(
                  value: '',
                  child: Text("The posting's language"),
                ),
                for (final language in data.languages)
                  DropdownMenuItem(
                    value: language,
                    child: Text(language, overflow: TextOverflow.ellipsis),
                  ),
                if (selected.isNotEmpty &&
                    selected != _otherLanguage &&
                    !data.languages.contains(selected))
                  DropdownMenuItem(
                    value: selected,
                    child: Text(selected, overflow: TextOverflow.ellipsis),
                  ),
                const DropdownMenuItem(
                  value: _otherLanguage,
                  child: Text('Other language…'),
                ),
              ],
              onChanged: editable ? _onLanguageChanged : null,
            ),
          ),
          if (_addingCustom) ...[
            const SizedBox(height: 8),
            TextFormField(
              key: const ValueKey('writing-custom-language'),
              controller: _customLanguage,
              enabled: editable,
              textInputAction: TextInputAction.done,
              decoration: InputDecoration(
                labelText: 'Other language',
                hintText: 'e.g. Hebrew',
                helperText: 'Up to 60 characters.',
                errorText: _customError,
              ),
              onChanged: (_) => _onCustomLanguageChanged(),
            ),
          ],
        ],
      ),
    );
  }

  Widget _switch({
    required _WritingSettings data,
    required bool editable,
    required String field,
    required String label,
    required String subtitle,
  }) {
    final original = data.values[field]!;
    final value = (_edits[field] ?? original) == 'true';
    return SwitchListTile(
      key: ValueKey('writing-$field'),
      contentPadding: EdgeInsets.zero,
      title: Text(label),
      subtitle: Text(subtitle),
      value: value,
      onChanged: editable
          ? (next) => _change(field, next ? 'true' : 'false')
          : null,
    );
  }

  @override
  Widget build(BuildContext context) {
    final data = _data;
    final editable = _editable;
    final canRetry =
        widget.device.browser && data != null && _pending != null && !_busy;
    final canReview = editable && _formValid && _edits.isNotEmpty;
    final titleStyle = Theme.of(context).textTheme.titleMedium;
    final errorStyle = TextStyle(color: Theme.of(context).colorScheme.error);

    return PopScope<void>(
      canPop: !_busy && _edits.isEmpty && _pending == null,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && !_busy) _leave();
      },
      child: Scaffold(
        appBar: AppBar(
          title: const Text('Writing settings'),
          actions: [
            IconButton(
              tooltip: 'Reload writing settings',
              onPressed: _busy || _pending != null || !widget.device.browser
                  ? null
                  : () {
                      _load();
                    },
              icon: const Icon(Icons.refresh),
            ),
          ],
        ),
        bottomNavigationBar: data == null
            ? null
            : SafeArea(
                minimum: const EdgeInsets.all(16),
                child: FilledButton(
                  key: const ValueKey('writing-submit'),
                  onPressed: _busy || !(canRetry || canReview) ? null : _submit,
                  child: Text(
                    _pending == null ? 'Review changes' : 'Retry same changes',
                  ),
                ),
              ),
        body: SafeArea(
          child: ListView(
            padding: const EdgeInsets.all(20),
            children: [
              if (_busy) const LinearProgressIndicator(),
              if (_problem != null) ...[
                Semantics(
                  liveRegion: true,
                  child: Text(_problem!, style: errorStyle),
                ),
                const SizedBox(height: 8),
              ],
              if (_notice != null) ...[
                Semantics(liveRegion: true, child: Text(_notice!)),
                const SizedBox(height: 8),
              ],
              if (data == null && _busy)
                const Padding(
                  padding: EdgeInsets.symmetric(vertical: 24),
                  child: Text('Loading writing settings…'),
                ),
              if (data != null) ...[
                const Text(
                  'These defaults apply to all profiles, including existing drafts. Sent snapshots stay unchanged.',
                ),
                const SizedBox(height: 16),
                Text('AI writing', style: titleStyle),
                const SizedBox(height: 4),
                Padding(
                  padding: const EdgeInsets.symmetric(vertical: 8),
                  child: TextFormField(
                    key: const ValueKey('writing-timeout'),
                    controller: _timeout,
                    enabled: editable,
                    keyboardType: TextInputType.number,
                    decoration: InputDecoration(
                      labelText: 'Timeout, in seconds',
                      helperText:
                          'Leave empty for the default, or enter 5 to 3600.',
                      errorText: _timeoutError,
                    ),
                    onChanged: (_) => _onTimeoutChanged(),
                  ),
                ),
                _choice(
                  data: data,
                  editable: editable,
                  field: 'aiThinking',
                  label: 'Thinking',
                  choices: _thinkingChoices,
                ),
                _choice(
                  data: data,
                  editable: editable,
                  field: 'creativity',
                  label: 'Creativity',
                  choices: _creativityChoices,
                ),
                _switch(
                  data: data,
                  editable: editable,
                  field: 'strict',
                  label: 'Never invent experience',
                  subtitle: 'Drafts may only use facts from your profile.',
                ),
                const SizedBox(height: 20),
                Text('Documents', style: titleStyle),
                const SizedBox(height: 4),
                _choice(
                  data: data,
                  editable: editable,
                  field: 'paper',
                  label: 'Paper size',
                  choices: _paperChoices,
                ),
                _choice(
                  data: data,
                  editable: editable,
                  field: 'dateFormat',
                  label: 'Date format',
                  choices: _dateChoices,
                ),
                _languageField(data, editable),
                _switch(
                  data: data,
                  editable: editable,
                  field: 'includeRefs',
                  label: 'Include references',
                  subtitle: 'Add references when a posting asks for them.',
                ),
                _switch(
                  data: data,
                  editable: editable,
                  field: 'entrySkills',
                  label: "Show each entry's skills",
                  subtitle: 'The skills you linked to a role or project.',
                ),
                const SizedBox(height: 16),
              ],
              if (!_busy && widget.device.browser && (data == null || _stale))
                OutlinedButton(
                  key: const ValueKey('writing-reload'),
                  onPressed: () {
                    _load();
                  },
                  child: const Text('Reload settings'),
                ),
            ],
          ),
        ),
      ),
    );
  }
}
