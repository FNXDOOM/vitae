import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../data/live_api.dart';
import '../data/workplace_countries.dart';
import 'workspace_panel.dart';

const _searchLimit = 3;
const _experienceOptions = <String, String>{
  'any': 'Any level',
  'intern': 'Internship',
  'junior': 'Entry level',
  'mid': 'Mid level',
  'senior': 'Senior',
  'lead': 'Lead or director',
};
const _postedOptions = <String, String>{
  'any': 'Any time',
  'day': 'Past day',
  '3days': 'Past 3 days',
  'week': 'Past week',
  'month': 'Past month',
};
const _coversOptions = <String, String>{
  'any': 'Any amount',
  'half': 'At least half of the requirements',
  'two-thirds': 'At least two thirds of the requirements',
  'all': 'All of the requirements',
};
const _radiusOptions = <int>[10, 25, 50, 100, 200];
const _settingFields = <String>[
  'enabled',
  'hour',
  'covers',
  'maxScores',
  'maxDrafts',
  'autoDraft',
];

Json _copyJson(dynamic value) {
  if (value is! Map) return <String, dynamic>{};
  return <String, dynamic>{
    for (final entry in value.entries) entry.key.toString(): entry.value,
  };
}

List<Json> _jsonRows(dynamic value) {
  if (value is! List) return <Json>[];
  return <Json>[
    for (final row in value)
      if (row is Map) _copyJson(row),
  ];
}

String _countryLabel(String code) {
  if (code.isEmpty) return 'Choose a country';
  return workplaceCountryNames[code.toLowerCase()] ?? code.toUpperCase();
}

Future<bool> _confirmAction(
  BuildContext context, {
  required String title,
  required String message,
  required String confirmLabel,
  bool destructive = false,
}) async {
  final confirmed = await showDialog<bool>(
    context: context,
    builder: (dialogContext) => AlertDialog(
      title: Text(title),
      content: Text(message),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(dialogContext, false),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: () => Navigator.pop(dialogContext, true),
          style: destructive
              ? FilledButton.styleFrom(
                  backgroundColor: Theme.of(dialogContext).colorScheme.error,
                )
              : null,
          child: Text(confirmLabel),
        ),
      ],
    ),
  );
  return confirmed == true;
}

/// Presentation-only workspace agent controls.
///
/// All commands are emitted to [submit]; this widget does not persist or call
/// an API. The owner should refresh [data] after accepting a command.
class AgentPanel extends StatefulWidget {
  const AgentPanel({
    super.key,
    this.checkCoverage,
    required this.data,
    required this.writable,
    required this.destructive,
    required this.submit,
  });

  final Json data;
  final VoidCallback? checkCoverage;
  final bool writable;
  final bool destructive;
  final ValueChanged<Json> submit;

  @override
  State<AgentPanel> createState() => _AgentPanelState();
}

class _AgentPanelState extends State<AgentPanel> {
  bool _addingSearch = false;
  String? _editingSearchId;

  Json get _settings => _copyJson(widget.data['settings']);

  List<Json> get _items => _jsonRows(widget.data['items']);

  List<Json> get _profiles => _jsonRows(widget.data['profiles']);

  String? get _selectedProfileId {
    final value = widget.data['profileId'];
    return value is String && value.isNotEmpty ? value : null;
  }

  void _submit(Json command) {
    if (!widget.writable) return;
    widget.submit(command);
  }

  Future<void> _setSearchEnabled(Json search, bool enabled) async {
    if (!widget.writable) return;
    if (enabled) {
      final query = _copyJson(search['query']);
      if ((query['country'] as String? ?? '').trim().isEmpty) {
        await _confirmAction(
          context,
          title: 'Choose a country first',
          message: 'Edit this search and choose a country before enabling it.',
          confirmLabel: 'Got it',
        );
        return;
      }
      final confirmed = await _confirmAction(
        context,
        title: 'Enable automatic search?',
        message:
            'This search can run during the job agent’s scheduled work. It may ask enabled job portals for postings and score them. Nothing will be applied or sent.',
        confirmLabel: 'Enable search',
      );
      if (!mounted || !confirmed || !widget.writable) return;
    }
    _submit({'action': 'ENABLE', 'id': search['id'], 'enabled': enabled});
  }

  Future<void> _deleteSearch(Json search) async {
    if (!widget.writable || !widget.destructive) return;
    final name = search['name'] as String? ?? 'this search';
    final confirmed = await _confirmAction(
      context,
      title: 'Delete “$name”?',
      message:
          'This permanently removes the recurring search. Existing candidates and their historical search labels stay in the review queue; saved postings and applications are not deleted. This cannot be undone.',
      confirmLabel: 'Delete search',
      destructive: true,
    );
    if (!mounted || !confirmed || !widget.writable || !widget.destructive) {
      return;
    }
    _submit({'action': 'DELETE', 'id': search['id'], 'confirm': true});
  }

  void _moveSearch(Json search, String direction) {
    if (!widget.writable || (direction != 'up' && direction != 'down')) return;
    _submit({'action': 'MOVE', 'id': search['id'], 'direction': direction});
  }

  void _editSearch(Json search) {
    if (!widget.writable) return;
    setState(() {
      _addingSearch = false;
      _editingSearchId = search['id'] as String?;
    });
  }

  void _startNewSearch() {
    if (!widget.writable || _items.length >= _searchLimit) return;
    setState(() {
      _addingSearch = true;
      _editingSearchId = null;
    });
  }

  void _cancelSearchEdit() {
    setState(() {
      _addingSearch = false;
      _editingSearchId = null;
    });
  }

  void _saveSearch(Json command) {
    if (!widget.writable) return;
    _submit(command);
    _cancelSearchEdit();
  }

  String _searchSummary(Json search) {
    final query = _copyJson(search['query']);
    final keywords = query['keywords'] as String? ?? '';
    final place = query['place'] as String? ?? '';
    final country = query['country'] as String? ?? '';
    final radius = query['radiusKm'];
    final parts = <String>[
      if (keywords.isNotEmpty) keywords,
      if (place.isNotEmpty) place,
      _countryLabel(country),
      if (place.isNotEmpty && radius is int) '$radius km',
      if (query['remoteOnly'] == true) 'Remote only',
      if (query['postedWithin'] is String && query['postedWithin'] != 'any')
        _postedOptions[query['postedWithin']] ?? '',
    ].where((part) => part.isNotEmpty).toList();
    return parts.join(' · ');
  }

  String _profileLabel(dynamic profileId) {
    if (profileId is! String || profileId.isEmpty) return 'Default profile';
    for (final profile in _profiles) {
      if (profile['id'] == profileId) {
        return profile['name'] as String? ?? 'Profile';
      }
    }
    return 'Unavailable profile';
  }

  @override
  Widget build(BuildContext context) {
    final items = _items;
    final editing = _editingSearchId == null
        ? null
        : items.where((search) => search['id'] == _editingSearchId).firstOrNull;

    return WorkspacePanel(
      padding: const EdgeInsets.all(20),
      children: [
        Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('Job agent', style: Theme.of(context).textTheme.headlineSmall),
            const SizedBox(height: 8),
            const Text(
              'Once a day it runs enabled searches and scores new postings. It never sends or applies.',
            ),
            if (!widget.writable) ...[
              const SizedBox(height: 12),
              const Text(
                'Read-only access. Changes are disabled on this device.',
              ),
            ],
            const SizedBox(height: 20),
            _AgentSettingsForm(
              settings: _settings,
              writable: widget.writable,
              submit: _submit,
            ),
            const SizedBox(height: 28),
            Text(
              'Recurring searches (${items.length}/$_searchLimit)',
              style: Theme.of(context).textTheme.titleLarge,
            ),
            const SizedBox(height: 6),
            const Text(
              'Enabled searches run in this order. Up to three named searches are kept, including disabled ones.',
            ),
            if (widget.checkCoverage != null) ...[
              const Text(
                'The agent uses enabled portals that cover the selected country. It skips the Bundesagentur für Arbeit.',
              ),
              TextButton.icon(
                icon: const Icon(Icons.open_in_new),
                label: const Text('Check portal coverage in Vitae'),
                onPressed: widget.checkCoverage,
              ),
            ],
            if (items.isEmpty) ...[
              const SizedBox(height: 12),
              const Text('No recurring searches yet.'),
            ],
            for (var index = 0; index < items.length; index += 1) ...[
              const SizedBox(height: 12),
              _searchCard(items[index], index, items.length),
            ],
            if (_addingSearch || editing != null) ...[
              const SizedBox(height: 16),
              _RecurringSearchEditor(
                key: ValueKey(
                  _addingSearch ? 'new-agent-search' : _editingSearchId,
                ),
                search: editing,
                profiles: _profiles,
                selectedProfileId: _selectedProfileId,
                writable: widget.writable,
                onCancel: _cancelSearchEdit,
                onSave: _saveSearch,
              ),
            ] else ...[
              const SizedBox(height: 16),
              OutlinedButton.icon(
                key: const ValueKey('agent-add-search'),
                onPressed: widget.writable && items.length < _searchLimit
                    ? _startNewSearch
                    : null,
                icon: const Icon(Icons.add),
                label: const Text('Add search'),
              ),
            ],
          ],
        ),
      ],
    );
  }

  Widget _searchCard(Json search, int index, int count) {
    final id = search['id'] as String? ?? '';
    final name = search['name'] as String? ?? 'Unnamed search';
    final enabled = search['enabled'] == true;
    final profileId = search['profileId'];

    return Card(
      child: Padding(
        padding: const EdgeInsets.fromLTRB(8, 4, 12, 12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            SwitchListTile(
              key: ValueKey('agent-search-toggle-$id'),
              contentPadding: const EdgeInsets.symmetric(horizontal: 8),
              title: Text(name),
              subtitle: Text(enabled ? 'Enabled' : 'Disabled'),
              value: enabled,
              onChanged: widget.writable
                  ? (value) => _setSearchEnabled(search, value)
                  : null,
            ),
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 12),
              child: Text(_searchSummary(search)),
            ),
            if (_profiles.isNotEmpty) ...[
              const SizedBox(height: 4),
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 12),
                child: Text(
                  search['allProfiles'] == true
                      ? 'Scores every profile'
                      : 'Profile: ${_profileLabel(profileId)}',
                ),
              ),
            ],
            const SizedBox(height: 8),
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 4),
              child: Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  OutlinedButton(
                    key: ValueKey('agent-edit-$id'),
                    onPressed: widget.writable
                        ? () => _editSearch(search)
                        : null,
                    child: const Text('Edit'),
                  ),
                  OutlinedButton(
                    key: ValueKey('agent-move-up-$id'),
                    onPressed: widget.writable && index > 0
                        ? () => _moveSearch(search, 'up')
                        : null,
                    child: const Text('Move up'),
                  ),
                  OutlinedButton(
                    key: ValueKey('agent-move-down-$id'),
                    onPressed: widget.writable && index < count - 1
                        ? () => _moveSearch(search, 'down')
                        : null,
                    child: const Text('Move down'),
                  ),
                  if (widget.destructive)
                    TextButton(
                      key: ValueKey('agent-delete-$id'),
                      onPressed: widget.writable
                          ? () => _deleteSearch(search)
                          : null,
                      style: TextButton.styleFrom(
                        foregroundColor: Theme.of(context).colorScheme.error,
                      ),
                      child: const Text('Delete'),
                    ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _AgentSettingsForm extends StatefulWidget {
  const _AgentSettingsForm({
    required this.settings,
    required this.writable,
    required this.submit,
  });

  final Json settings;
  final bool writable;
  final ValueChanged<Json> submit;

  @override
  State<_AgentSettingsForm> createState() => _AgentSettingsFormState();
}

class _AgentSettingsFormState extends State<_AgentSettingsForm> {
  late Json _original;
  late Json _draft;

  @override
  void initState() {
    super.initState();
    _reset(widget.settings);
  }

  @override
  void didUpdateWidget(covariant _AgentSettingsForm oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (_settingsDiffer(oldWidget.settings, widget.settings)) {
      _reset(widget.settings);
    }
  }

  bool _settingsDiffer(Json first, Json second) {
    return _settingFields.any((field) => first[field] != second[field]);
  }

  void _reset(Json settings) {
    final hour = settings['hour'];
    final maxScores = settings['maxScores'];
    final maxDrafts = settings['maxDrafts'];
    final covers = settings['covers'];
    _original = {
      'enabled': settings['enabled'] is bool ? settings['enabled'] : false,
      'hour': hour is int ? hour.clamp(0, 23).toInt() : 8,
      'covers': _coversOptions.containsKey(covers) ? covers : 'any',
      'maxScores': maxScores is int ? maxScores.clamp(1, 30).toInt() : 15,
      'maxDrafts': maxDrafts is int ? maxDrafts.clamp(0, 10).toInt() : 0,
      'autoDraft': settings['autoDraft'] is bool
          ? settings['autoDraft']
          : false,
    };
    _draft = Map<String, dynamic>.from(_original);
  }

  Json get _changes => {
    for (final field in _settingFields)
      if (_draft[field] != _original[field]) field: _draft[field],
  };

  Future<void> _changeBoolean(String field, bool value) async {
    if (!widget.writable) return;
    if (value && field == 'enabled') {
      final confirmed = await _confirmAction(
        context,
        title: 'Turn on the job agent?',
        message:
            'The agent will automatically search enabled portals and score new postings on its schedule. It will not apply or send anything.',
        confirmLabel: 'Turn on agent',
      );
      if (!mounted || !confirmed || !widget.writable) return;
    } else if (value && field == 'autoDraft') {
      final confirmed = await _confirmAction(
        context,
        title: 'Prepare drafts automatically?',
        message:
            'The agent will send posting details and your profile to your configured AI provider to prepare resumes and cover letters. This may incur provider charges. Nothing will be sent to an employer.',
        confirmLabel: 'Prepare drafts',
      );
      if (!mounted || !confirmed || !widget.writable) return;
    }
    setState(() => _draft[field] = value);
  }

  void _save() {
    if (!widget.writable) return;
    final changes = _changes;
    if (changes.isEmpty) return;
    widget.submit({'action': 'SETTINGS', 'changes': changes});
    setState(() => _original = Map<String, dynamic>.from(_draft));
  }

  @override
  Widget build(BuildContext context) {
    final writable = widget.writable;
    final autoDraft = _draft['autoDraft'] as bool;
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            SwitchListTile(
              key: const ValueKey('agent-setting-enabled'),
              contentPadding: EdgeInsets.zero,
              title: const Text('Run the job agent'),
              subtitle: Text(
                _draft['enabled'] == true
                    ? 'On. Enabled searches can run once a day.'
                    : 'Off. Nothing is searched or scored until it is on.',
              ),
              value: _draft['enabled'] as bool,
              onChanged: writable
                  ? (value) => _changeBoolean('enabled', value)
                  : null,
            ),
            const SizedBox(height: 12),
            DropdownButtonFormField<int>(
              key: const ValueKey('agent-setting-hour'),
              isExpanded: true,
              initialValue: _draft['hour'] as int,
              decoration: const InputDecoration(
                labelText: 'Runs after',
                helperText: 'Your local time',
              ),
              items: [
                for (var hour = 0; hour < 24; hour += 1)
                  DropdownMenuItem(
                    value: hour,
                    child: Text('${hour.toString().padLeft(2, '0')}:00'),
                  ),
              ],
              onChanged: writable
                  ? (value) {
                      if (value != null) setState(() => _draft['hour'] = value);
                    }
                  : null,
            ),
            const SizedBox(height: 12),
            DropdownButtonFormField<String>(
              key: const ValueKey('agent-setting-covers'),
              isExpanded: true,
              initialValue: _draft['covers'] as String,
              decoration: const InputDecoration(
                labelText: 'Keep postings that cover',
                helperText:
                    'How much of the listed requirements a profile must cover.',
              ),
              items: [
                for (final entry in _coversOptions.entries)
                  DropdownMenuItem(value: entry.key, child: Text(entry.value)),
              ],
              onChanged: writable
                  ? (value) {
                      if (value != null) {
                        setState(() => _draft['covers'] = value);
                      }
                    }
                  : null,
            ),
            const SizedBox(height: 12),
            DropdownButtonFormField<int>(
              key: const ValueKey('agent-setting-max-scores'),
              isExpanded: true,
              initialValue: _draft['maxScores'] as int,
              decoration: const InputDecoration(
                labelText: 'Postings scored per run',
              ),
              items: [
                for (var count = 1; count <= 30; count += 1)
                  DropdownMenuItem(value: count, child: Text('$count')),
              ],
              onChanged: writable
                  ? (value) {
                      if (value != null) {
                        setState(() => _draft['maxScores'] = value);
                      }
                    }
                  : null,
            ),
            const SizedBox(height: 12),
            DropdownButtonFormField<int>(
              key: const ValueKey('agent-setting-max-drafts'),
              isExpanded: true,
              initialValue: _draft['maxDrafts'] as int,
              decoration: InputDecoration(
                labelText: 'Drafts per run, at most',
                helperText: autoDraft
                    ? null
                    : 'Turn on Prepare drafts on its own first.',
              ),
              items: [
                for (var count = 0; count <= 10; count += 1)
                  DropdownMenuItem(value: count, child: Text('$count')),
              ],
              onChanged: writable && autoDraft
                  ? (value) {
                      if (value != null) {
                        setState(() => _draft['maxDrafts'] = value);
                      }
                    }
                  : null,
            ),
            const SizedBox(height: 8),
            SwitchListTile(
              key: const ValueKey('agent-setting-auto-draft'),
              contentPadding: EdgeInsets.zero,
              title: const Text('Prepare drafts on its own'),
              subtitle: Text(
                autoDraft
                    ? 'Prepares up to ${_draft['maxDrafts']} drafts for review.'
                    : 'Off. You choose which postings get a draft.',
              ),
              value: autoDraft,
              onChanged: writable
                  ? (value) => _changeBoolean('autoDraft', value)
                  : null,
            ),
            const SizedBox(height: 8),
            Align(
              alignment: Alignment.centerRight,
              child: FilledButton(
                key: const ValueKey('agent-save-settings'),
                onPressed: writable && _changes.isNotEmpty ? _save : null,
                child: const Text('Save settings'),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _RecurringSearchEditor extends StatefulWidget {
  const _RecurringSearchEditor({
    super.key,
    required this.search,
    required this.profiles,
    required this.selectedProfileId,
    required this.writable,
    required this.onCancel,
    required this.onSave,
  });

  final Json? search;
  final List<Json> profiles;
  final String? selectedProfileId;
  final bool writable;
  final VoidCallback onCancel;
  final ValueChanged<Json> onSave;

  @override
  State<_RecurringSearchEditor> createState() => _RecurringSearchEditorState();
}

class _RecurringSearchEditorState extends State<_RecurringSearchEditor> {
  final _formKey = GlobalKey<FormState>();
  late final TextEditingController _nameController;
  late final TextEditingController _keywordsController;
  late final TextEditingController _placeController;
  late final TextEditingController _payController;
  late Json _query;
  late bool _enabled;
  late bool _wasEnabled;
  late bool _allProfiles;
  late String? _profileId;

  bool get _isNew => widget.search == null;

  Json _defaults(String? id) {
    final profile = widget.profiles.where((p) => p['id'] == id).firstOrNull;
    final defaults = _copyJson(profile?['defaults']);
    if (defaults.isEmpty) return defaults;
    final name = defaults.remove('country')?.toString().trim().toLowerCase();
    const aliases = {
      'usa': 'us',
      'united states of america': 'us',
      'america': 'us',
      'uk': 'gb',
      'great britain': 'gb',
      'britain': 'gb',
      'england': 'gb',
      'scotland': 'gb',
      'wales': 'gb',
      'northern ireland': 'gb',
      'holland': 'nl',
      'the netherlands': 'nl',
      'czech republic': 'cz',
      'uae': 'ae',
      'korea': 'kr',
      'turkey': 'tr',
      'deutschland': 'de',
      'österreich': 'at',
      'schweiz': 'ch',
    };
    final code =
        aliases[name] ??
        workplaceCountryNames.entries
            .where((e) => e.key == name || e.value.toLowerCase() == name)
            .firstOrNull
            ?.key;
    if (code != null) defaults['country'] = code;
    return defaults;
  }

  @override
  void initState() {
    super.initState();
    final search = widget.search;
    final savedQuery = search == null
        ? _defaults(widget.selectedProfileId)
        : _copyJson(search['query']);
    _query = {
      'keywords': '',
      'place': '',
      'country': '',
      'radiusKm': 25,
      'remoteOnly': false,
      'postedWithin': 'any',
      ...savedQuery,
    };
    _nameController = TextEditingController(
      text: search?['name'] as String? ?? '',
    );
    _keywordsController = TextEditingController(
      text: _query['keywords'] as String? ?? '',
    );
    _placeController = TextEditingController(
      text: _query['place'] as String? ?? '',
    );
    final payMin = _query['payMin'];
    _payController = TextEditingController(
      text: payMin is int ? '$payMin' : '',
    );
    _enabled = search?['enabled'] is bool ? search!['enabled'] as bool : true;
    _wasEnabled = search?['enabled'] == true;
    _allProfiles = search?['allProfiles'] == true;
    if (search != null && search.containsKey('profileId')) {
      _profileId = search['profileId'] as String?;
    } else {
      _profileId = widget.selectedProfileId;
    }
  }

  @override
  void dispose() {
    _nameController.dispose();
    _keywordsController.dispose();
    _placeController.dispose();
    _payController.dispose();
    super.dispose();
  }

  void _patchQuery(Json changes) {
    setState(() => _query = {..._query, ...changes});
  }

  void _selectExperience(String value) {
    setState(() {
      if (value == 'any') {
        _query['experience'] = 'any';
        _query.remove('experienceTo');
      } else {
        _query['experience'] = value;
        _query.remove('experienceTo');
      }
    });
  }

  void _selectExperienceTo(String value) {
    final experience = _query['experience'] as String?;
    setState(() {
      if (value == experience) {
        _query.remove('experienceTo');
      } else {
        _query['experienceTo'] = value;
      }
    });
  }

  void _changePay(String value) {
    final digits = value.replaceAll(RegExp(r'\D'), '');
    if (digits.isEmpty || int.tryParse(digits) == 0) {
      setState(() {
        _query.remove('payMin');
        _query.remove('payReach');
        _query.remove('payNeedsSalary');
        _query.remove('payNeedsCurrency');
      });
      return;
    }
    final amount = int.tryParse(digits);
    if (amount != null) _patchQuery({'payMin': amount});
  }

  Future<void> _save() async {
    if (!widget.writable || !(_formKey.currentState?.validate() ?? false)) {
      return;
    }
    if (_enabled &&
        (!_wasEnabled ||
            (_allProfiles && widget.search?['allProfiles'] != true))) {
      final confirmed = await _confirmAction(
        context,
        title: 'Enable automatic search?',
        message:
            'This search can run during the job agent’s scheduled work. It may ask enabled job portals for postings and score them. Nothing will be applied or sent.',
        confirmLabel: 'Enable search',
      );
      if (!mounted || !confirmed || !widget.writable) return;
    }
    final query = Map<String, dynamic>.from(_query);
    query['keywords'] = _keywordsController.text;
    query['place'] = _placeController.text;
    final command = <String, dynamic>{
      'action': 'SAVE',
      if (!_isNew) 'id': widget.search!['id'],
      'name': _nameController.text,
      'profileId': _profileId,
      if (_allProfiles || widget.search?['allProfiles'] == true)
        'allProfiles': _allProfiles,
      'enabled': _enabled,
      'query': query,
    };
    widget.onSave(command);
  }

  @override
  Widget build(BuildContext context) {
    final experience = _query['experience'] as String? ?? 'any';
    final country = (_query['country'] as String? ?? '').toLowerCase();
    final radiusKm = _query['radiusKm'];
    final postedWithin = _query['postedWithin'] as String? ?? 'any';
    final enabled = _enabled;
    final countries = <MapEntry<String, String>>[
      ...workplaceCountryNames.entries,
    ];
    if (country.isNotEmpty &&
        !workplaceCountryNames.containsKey(country.toLowerCase())) {
      countries.insert(0, MapEntry(country, country.toUpperCase()));
    }
    final experienceStart = _experienceOptions.keys.toList().indexOf(
      experience,
    );
    final upToOptions = experienceStart < 0
        ? <String>[]
        : _experienceOptions.keys.toList().skip(experienceStart).toList();
    var storedExperienceTo = _query['experienceTo'] as String? ?? experience;
    if (!upToOptions.contains(storedExperienceTo)) {
      storedExperienceTo = experience;
    }

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Form(
          key: _formKey,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                _isNew ? 'Add recurring search' : 'Edit search',
                style: Theme.of(context).textTheme.titleLarge,
              ),
              const SizedBox(height: 16),
              TextFormField(
                key: const ValueKey('agent-search-name'),
                controller: _nameController,
                readOnly: !widget.writable,
                maxLength: 100,
                decoration: const InputDecoration(labelText: 'Search name'),
                validator: (value) {
                  if ((value ?? '').trim().isEmpty) {
                    return 'Give the search a name.';
                  }
                  if ((value ?? '').trim().length > 100) {
                    return 'Use no more than 100 characters.';
                  }
                  return null;
                },
              ),
              if (widget.profiles.length > 1) ...[
                const SizedBox(height: 12),
                SwitchListTile(
                  title: const Text('Score every profile'),
                  subtitle: const Text(
                    'This can use more scoring requests. Drafts use the best match.',
                  ),
                  value: _allProfiles,
                  onChanged: widget.writable
                      ? (v) => setState(() => _allProfiles = v)
                      : null,
                ),
                if (!_allProfiles) _profileField(),
              ],
              const SizedBox(height: 12),
              TextFormField(
                key: const ValueKey('agent-search-keywords'),
                controller: _keywordsController,
                readOnly: !widget.writable,
                maxLength: 200,
                decoration: const InputDecoration(
                  labelText: 'What',
                  hintText: 'Job title, skill or company',
                ),
                validator: (value) => (value ?? '').trim().isEmpty
                    ? 'Add what to look for.'
                    : null,
              ),
              const SizedBox(height: 12),
              TextFormField(
                key: const ValueKey('agent-search-place'),
                controller: _placeController,
                readOnly: !widget.writable,
                maxLength: 200,
                decoration: const InputDecoration(
                  labelText: 'Where',
                  hintText: 'City or region',
                ),
                onChanged: (value) {
                  if (value.trim().isEmpty) setState(() {});
                },
              ),
              const SizedBox(height: 12),
              DropdownButtonFormField<String>(
                key: const ValueKey('agent-search-country'),
                isExpanded: true,
                initialValue: country,
                decoration: const InputDecoration(labelText: 'Country'),
                items: [
                  const DropdownMenuItem(
                    value: '',
                    child: Text('Choose a country'),
                  ),
                  for (final entry in countries)
                    DropdownMenuItem(
                      value: entry.key,
                      child: Text(entry.value),
                    ),
                ],
                validator: (value) => enabled && (value ?? '').isEmpty
                    ? 'Choose a country for an enabled search.'
                    : null,
                onChanged: widget.writable
                    ? (value) {
                        if (value != null) {
                          _patchQuery({'country': value.toLowerCase()});
                        }
                      }
                    : null,
              ),
              const SizedBox(height: 12),
              DropdownButtonFormField<String>(
                key: const ValueKey('agent-search-radius'),
                isExpanded: true,
                initialValue: radiusKm is int ? '$radiusKm' : 'any',
                decoration: InputDecoration(
                  labelText: 'Within',
                  helperText: _placeController.text.trim().isEmpty
                      ? 'Add a place first.'
                      : null,
                ),
                items: [
                  for (final radius in _radiusOptions)
                    DropdownMenuItem(
                      value: '$radius',
                      child: Text('$radius km'),
                    ),
                  const DropdownMenuItem(
                    value: 'any',
                    child: Text('Any distance'),
                  ),
                ],
                onChanged:
                    widget.writable && _placeController.text.trim().isNotEmpty
                    ? (value) {
                        if (value == null) return;
                        _patchQuery({
                          'radiusKm': value == 'any' ? null : int.parse(value),
                        });
                      }
                    : null,
              ),
              const SizedBox(height: 12),
              DropdownButtonFormField<String>(
                key: const ValueKey('agent-search-posted'),
                isExpanded: true,
                initialValue: _postedOptions.containsKey(postedWithin)
                    ? postedWithin
                    : 'any',
                decoration: const InputDecoration(labelText: 'Posted'),
                items: [
                  for (final entry in _postedOptions.entries)
                    DropdownMenuItem(
                      value: entry.key,
                      child: Text(entry.value),
                    ),
                ],
                onChanged: widget.writable
                    ? (value) {
                        if (value != null) {
                          _patchQuery({'postedWithin': value});
                        }
                      }
                    : null,
              ),
              const SizedBox(height: 12),
              DropdownButtonFormField<String>(
                key: const ValueKey('agent-search-level'),
                isExpanded: true,
                initialValue: _experienceOptions.containsKey(experience)
                    ? experience
                    : 'any',
                decoration: const InputDecoration(
                  labelText: 'Level',
                  helperText:
                      'Read from each posting’s title and requested experience.',
                ),
                items: [
                  for (final entry in _experienceOptions.entries)
                    DropdownMenuItem(
                      value: entry.key,
                      child: Text(entry.value),
                    ),
                ],
                onChanged: widget.writable
                    ? (value) {
                        if (value != null) _selectExperience(value);
                      }
                    : null,
              ),
              if (experience != 'any' &&
                  _experienceOptions.containsKey(experience)) ...[
                const SizedBox(height: 12),
                DropdownButtonFormField<String>(
                  key: const ValueKey('agent-search-level-to'),
                  isExpanded: true,
                  initialValue: storedExperienceTo,
                  decoration: const InputDecoration(
                    labelText: 'Up to',
                    helperText: 'For a range, such as Senior to Lead.',
                  ),
                  items: [
                    for (final value in upToOptions)
                      DropdownMenuItem(
                        value: value,
                        child: Text(_experienceOptions[value] ?? value),
                      ),
                  ],
                  onChanged: widget.writable
                      ? (value) {
                          if (value != null) _selectExperienceTo(value);
                        }
                      : null,
                ),
              ],
              const SizedBox(height: 12),
              TextFormField(
                key: const ValueKey('agent-search-pay-min'),
                controller: _payController,
                readOnly: !widget.writable,
                keyboardType: TextInputType.number,
                inputFormatters: [
                  FilteringTextInputFormatter.digitsOnly,
                  LengthLimitingTextInputFormatter(9),
                ],
                decoration: const InputDecoration(
                  labelText: 'Pays at least',
                  hintText: 'Any',
                  helperText:
                      'Yearly amount in the searched country’s currency.',
                ),
                onChanged: _changePay,
                validator: (value) {
                  final amount = int.tryParse(value ?? '');
                  if (amount != null && amount > 100000000) {
                    return 'Use an amount of 100,000,000 or less.';
                  }
                  return null;
                },
              ),
              if (_query['payMin'] is int && (_query['payMin'] as int) > 0) ...[
                const SizedBox(height: 8),
                Text(
                  'When a posting…',
                  style: Theme.of(context).textTheme.titleSmall,
                ),
                CheckboxListTile(
                  key: const ValueKey('agent-search-pay-reach'),
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Only reaches it at the top of its range'),
                  subtitle: const Text('Keep it in that case.'),
                  value: _query['payReach'] == true,
                  onChanged: widget.writable
                      ? (value) => _setOptionalFlag('payReach', value == true)
                      : null,
                ),
                CheckboxListTile(
                  key: const ValueKey('agent-search-pay-needs-salary'),
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Keep postings with no stated salary'),
                  value: _query['payNeedsSalary'] != true,
                  onChanged: widget.writable
                      ? (keep) =>
                            _setOptionalFlag('payNeedsSalary', keep != true)
                      : null,
                ),
                CheckboxListTile(
                  key: const ValueKey('agent-search-pay-needs-currency'),
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Keep postings in another currency'),
                  value: _query['payNeedsCurrency'] != true,
                  onChanged: widget.writable
                      ? (keep) =>
                            _setOptionalFlag('payNeedsCurrency', keep != true)
                      : null,
                ),
              ],
              const SizedBox(height: 8),
              CheckboxListTile(
                key: const ValueKey('agent-search-remote'),
                contentPadding: EdgeInsets.zero,
                title: const Text('Remote only'),
                value: _query['remoteOnly'] == true,
                onChanged: widget.writable
                    ? (value) => _patchQuery({'remoteOnly': value == true})
                    : null,
              ),
              SwitchListTile(
                key: const ValueKey('agent-search-enabled'),
                contentPadding: EdgeInsets.zero,
                title: const Text('Enable this search'),
                subtitle: const Text(
                  'Enabled searches join automatic agent runs. Nothing is applied or sent.',
                ),
                value: _enabled,
                onChanged: widget.writable
                    ? (value) => setState(() => _enabled = value)
                    : null,
              ),
              const SizedBox(height: 12),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  FilledButton(
                    key: const ValueKey('agent-save-search'),
                    onPressed: widget.writable ? _save : null,
                    child: const Text('Save search'),
                  ),
                  OutlinedButton(
                    key: const ValueKey('agent-cancel-search'),
                    onPressed: widget.onCancel,
                    child: const Text('Cancel'),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _profileField() {
    final options = <String, String>{
      '': 'Default profile',
      for (final profile in widget.profiles)
        if (profile['id'] is String)
          profile['id'] as String: profile['name'] as String? ?? 'Profile',
    };
    final selected = _profileId ?? '';
    if (!options.containsKey(selected)) {
      options[selected] = 'Unavailable profile';
    }
    return DropdownButtonFormField<String>(
      key: const ValueKey('agent-search-profile'),
      isExpanded: true,
      initialValue: selected,
      decoration: const InputDecoration(labelText: 'Profile'),
      items: [
        for (final entry in options.entries)
          DropdownMenuItem(value: entry.key, child: Text(entry.value)),
      ],
      onChanged: widget.writable
          ? (value) => setState(() {
              _profileId = value?.isEmpty == true ? null : value;
              final defaults = _defaults(_profileId);
              if (defaults.isNotEmpty) {
                _query.remove('experienceTo');
                _query.addAll(defaults);
                _placeController.text = _query['place'] as String;
              }
            })
          : null,
    );
  }

  void _setOptionalFlag(String field, bool enabled) {
    setState(() {
      if (enabled) {
        _query[field] = true;
      } else {
        _query.remove(field);
      }
    });
  }
}
