import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:url_launcher/url_launcher.dart';

import '../data/live_api.dart';
import 'workspace_panel.dart';

const _arbeitsagenturNotice =
    "The Bundesagentur für Arbeit has no official API. Vitae searches it "
    "through the access its own job search uses, without its permission, and "
    "the BA's terms of use don't allow automated access. You choose this "
    "source on your own responsibility, and it can stop working at any time.";
const _arbeitsagenturTerms =
    'https://www.arbeitsagentur.de/datei/nutzungsbedingungen_ba036575.pdf';

class PreferencesPanel extends StatefulWidget {
  const PreferencesPanel({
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
  State<PreferencesPanel> createState() => _PreferencesPanelState();
}

class _PreferencesPanelState extends State<PreferencesPanel> {
  late final TextEditingController _daysController;
  late final TextEditingController _employersController;

  String get _employersText => (widget.data['employers'] as List? ?? const [])
      .whereType<String>()
      .join('\n');

  int? get _days => int.tryParse(_daysController.text.trim());

  bool get _validDays => _days != null && _days! >= 1 && _days! <= 60;

  @override
  void initState() {
    super.initState();
    _daysController = TextEditingController(
      text: '${widget.data['days'] ?? ''}',
    );
    _employersController = TextEditingController(text: _employersText);
  }

  @override
  void didUpdateWidget(covariant PreferencesPanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.data['days'] != widget.data['days']) {
      _daysController.text = '${widget.data['days'] ?? ''}';
    }
    if (_employersText !=
        (oldWidget.data['employers'] as List? ?? const [])
            .whereType<String>()
            .join('\n')) {
      _employersController.text = _employersText;
    }
  }

  @override
  void dispose() {
    _daysController.dispose();
    _employersController.dispose();
    super.dispose();
  }

  Future<void> _openArbeitsagenturTerms() async {
    try {
      await launchUrl(
        Uri.parse(_arbeitsagenturTerms),
        mode: LaunchMode.externalApplication,
      );
    } catch (_) {
      // The notice remains useful if this device cannot open external links.
    }
  }

  @override
  Widget build(BuildContext context) {
    final period = switch (widget.data['period']) {
      '90d' => '90d',
      'all' => 'all',
      _ => '30d',
    };
    final accepted = widget.data['accepted'] == true;
    final note = widget.data['note'] as String? ?? '';
    final hidden = widget.data['hidden'] == true;
    final daysError = _daysController.text.isNotEmpty && !_validDays
        ? 'Enter a number from 1 to 60.'
        : null;

    return WorkspacePanel(
      padding: const EdgeInsets.fromLTRB(20, 16, 20, 24),
      children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 640),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  'Workspace preferences',
                  style: Theme.of(context).textTheme.headlineSmall,
                ),
                if (!widget.writable) ...[
                  const SizedBox(height: 12),
                  const _ReadOnlyNotice(),
                ],
                const SizedBox(height: 24),
                Text('Period', style: Theme.of(context).textTheme.titleMedium),
                const SizedBox(height: 8),
                DropdownButtonFormField<String>(
                  key: const ValueKey('preferences-period'),
                  initialValue: period,
                  isExpanded: true,
                  decoration: const InputDecoration(
                    labelText: 'Workspace period',
                  ),
                  items: const [
                    DropdownMenuItem(value: '30d', child: Text('Last 30 days')),
                    DropdownMenuItem(value: '90d', child: Text('Last 90 days')),
                    DropdownMenuItem(value: 'all', child: Text('All time')),
                  ],
                  onChanged: widget.writable
                      ? (value) {
                          if (value != null && value != period) {
                            widget.submit({
                              'action': 'PERIOD',
                              'period': value,
                            });
                          }
                        }
                      : null,
                ),
                const SizedBox(height: 20),
                TextFormField(
                  key: const ValueKey('preferences-days'),
                  controller: _daysController,
                  enabled: widget.writable,
                  keyboardType: TextInputType.number,
                  inputFormatters: [FilteringTextInputFormatter.digitsOnly],
                  decoration: InputDecoration(
                    labelText: 'Days',
                    helperText: 'Choose between 1 and 60 days.',
                    errorText: daysError,
                  ),
                  onChanged: (_) => setState(() {}),
                ),
                const SizedBox(height: 8),
                FilledButton(
                  key: const ValueKey('preferences-save-days'),
                  onPressed: widget.writable && _validDays
                      ? () => widget.submit({'action': 'DAYS', 'days': _days!})
                      : null,
                  child: const Text('Save days'),
                ),
                const SizedBox(height: 20),
                TextFormField(
                  key: const ValueKey('preferences-employers'),
                  controller: _employersController,
                  enabled: widget.writable,
                  minLines: 3,
                  maxLines: 6,
                  maxLength: 20000,
                  keyboardType: TextInputType.multiline,
                  textInputAction: TextInputAction.newline,
                  decoration: const InputDecoration(
                    alignLabelWithHint: true,
                    labelText: 'Leave out these employers',
                    helperText: 'One employer per line.',
                  ),
                ),
                const SizedBox(height: 8),
                FilledButton(
                  key: const ValueKey('preferences-save-employers'),
                  onPressed: widget.writable
                      ? () => widget.submit({
                          'action': 'EMPLOYERS',
                          'text': _employersController.text,
                        })
                      : null,
                  child: const Text('Save employers'),
                ),
                const SizedBox(height: 24),
                if (widget.data['offered'] != false)
                  Card(
                    child: Padding(
                      padding: const EdgeInsets.all(16),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            'Bundesagentur für Arbeit',
                            style: Theme.of(context).textTheme.titleMedium,
                          ),
                          const SizedBox(height: 8),
                          const Text(_arbeitsagenturNotice),
                          Align(
                            alignment: Alignment.centerLeft,
                            child: TextButton(
                              onPressed: _openArbeitsagenturTerms,
                              child: const Text(
                                "The BA's terms of use (German)",
                              ),
                            ),
                          ),
                          if (!accepted)
                            CheckboxListTile(
                              key: const ValueKey('preferences-accept'),
                              contentPadding: EdgeInsets.zero,
                              controlAffinity: ListTileControlAffinity.leading,
                              title: const Text(
                                'I understand, and choose this source myself',
                              ),
                              value: false,
                              onChanged: widget.writable
                                  ? (value) {
                                      if (value == true) {
                                        widget.submit({
                                          'action': 'ACCEPT',
                                          'confirm': true,
                                        });
                                      }
                                    }
                                  : null,
                            ),
                        ],
                      ),
                    ),
                  ),
                if (note.isNotEmpty) ...[
                  const SizedBox(height: 24),
                  Text(
                    "Today's note",
                    style: Theme.of(context).textTheme.titleMedium,
                  ),
                  const SizedBox(height: 8),
                  if (hidden)
                    const Text('Hidden for today.')
                  else ...[
                    Text(note),
                    const SizedBox(height: 8),
                    Align(
                      alignment: Alignment.centerLeft,
                      child: TextButton(
                        key: const ValueKey('preferences-hide-note'),
                        onPressed: widget.writable
                            ? () => widget.submit({'action': 'HIDE'})
                            : null,
                        child: const Text('Hide for today'),
                      ),
                    ),
                  ],
                ],
              ],
            ),
          ),
        ),
      ],
    );
  }
}

class GapPanel extends StatefulWidget {
  const GapPanel({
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
  State<GapPanel> createState() => _GapPanelState();
}

class _GapPanelState extends State<GapPanel> {
  final TextEditingController _nameController = TextEditingController();
  final TextEditingController _evidenceController = TextEditingController();
  String _roleId = '';

  List<({String id, String company, String role})> get _roles {
    final items = widget.data['items'] as List? ?? const [];
    return [
      for (final item in items.whereType<Json>())
        (
          id: item['id'] as String,
          company: item['company'] as String,
          role: item['role'] as String,
        ),
    ];
  }

  @override
  void didUpdateWidget(covariant GapPanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!_roles.any((item) => item.id == _roleId)) _roleId = '';
  }

  @override
  void dispose() {
    _nameController.dispose();
    _evidenceController.dispose();
    super.dispose();
  }

  void _addSkill() {
    final name = _nameController.text.trim();
    if (!widget.writable || name.isEmpty || name.length > 100) return;
    final roleId = _roles.any((role) => role.id == _roleId) ? _roleId : '';
    widget.submit({
      'action': 'ADD',
      'name': name,
      'roleId': roleId,
      'evidence': roleId.isEmpty ? '' : _evidenceController.text.trim(),
    });
  }

  @override
  Widget build(BuildContext context) {
    final roles = _roles;
    final selectedRoleExists = roles.any((role) => role.id == _roleId);
    final selectedRole = selectedRoleExists ? _roleId : '';
    final name = _nameController.text.trim();

    return WorkspacePanel(
      padding: const EdgeInsets.fromLTRB(20, 16, 20, 24),
      children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 640),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  'Add a skill from this gap',
                  style: Theme.of(context).textTheme.headlineSmall,
                ),
                if (!widget.writable) ...[
                  const SizedBox(height: 12),
                  const _ReadOnlyNotice(),
                ],
                const SizedBox(height: 20),
                TextFormField(
                  key: const ValueKey('gap-skill-name'),
                  controller: _nameController,
                  enabled: widget.writable,
                  maxLength: 100,
                  textCapitalization: TextCapitalization.sentences,
                  decoration: const InputDecoration(
                    labelText: 'Skill name',
                    hintText: 'For example, payment systems',
                  ),
                  onChanged: (_) => setState(() {}),
                ),
                const SizedBox(height: 16),
                DropdownButtonFormField<String>(
                  key: const ValueKey('gap-skill-role'),
                  initialValue: selectedRole,
                  isExpanded: true,
                  decoration: const InputDecoration(
                    labelText: 'Where did you use it?',
                    helperText:
                        'Optional. Choose Profile only to leave it unlinked.',
                  ),
                  items: [
                    const DropdownMenuItem(
                      value: '',
                      child: Text('Profile only'),
                    ),
                    for (final role in roles)
                      DropdownMenuItem(
                        value: role.id,
                        child: Text(_roleLabel(role)),
                      ),
                  ],
                  onChanged: widget.writable
                      ? (value) => setState(() => _roleId = value ?? '')
                      : null,
                ),
                if (selectedRole.isNotEmpty) ...[
                  const SizedBox(height: 16),
                  TextFormField(
                    key: const ValueKey('gap-skill-evidence'),
                    controller: _evidenceController,
                    enabled: widget.writable,
                    minLines: 3,
                    maxLines: 5,
                    maxLength: 500,
                    keyboardType: TextInputType.multiline,
                    textInputAction: TextInputAction.newline,
                    decoration: const InputDecoration(
                      alignLabelWithHint: true,
                      labelText: 'What did you do?',
                      helperText: 'Optional · 500-character limit.',
                    ),
                  ),
                ],
                const SizedBox(height: 20),
                FilledButton(
                  key: const ValueKey('gap-skill-add'),
                  onPressed: widget.writable && name.isNotEmpty
                      ? _addSkill
                      : null,
                  child: const Text('Add skill'),
                ),
              ],
            ),
          ),
        ),
      ],
    );
  }

  String _roleLabel(({String id, String company, String role}) item) {
    final company = item.company.trim();
    final role = item.role.trim();
    if (company.isNotEmpty && role.isNotEmpty) return '$company · $role';
    return company.isNotEmpty ? company : role;
  }
}

class _ReadOnlyNotice extends StatelessWidget {
  const _ReadOnlyNotice();

  @override
  Widget build(BuildContext context) => const Card(
    child: Padding(
      padding: EdgeInsets.all(12),
      child: Text(
        'Read-only access. Changes cannot be saved from this device.',
      ),
    ),
  );
}
