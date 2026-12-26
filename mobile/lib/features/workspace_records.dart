import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../data/live_api.dart';

const _startupStatuses = <String, String>{
  'NEW': 'New',
  'SAVED': 'Saved',
  'CONTACTED': 'Contacted',
  'DISMISSED': 'Dismissed',
};

const _applicationStatuses = <String, String>{
  'DRAFT': 'Draft',
  'SENT': 'Sent',
  'SCREENING': 'Screening',
  'INTERVIEW': 'Interview',
  'OFFER': 'Offer',
  'ACCEPTED': 'Accepted',
  'REJECTED': 'Rejected',
  'DECLINED': 'Declined',
};

String _statusLabel(String status, Map<String, String> labels) =>
    labels[status] ?? status;

TextInputFormatter _utf16Limit(int maxUnits) =>
    TextInputFormatter.withFunction((oldValue, newValue) {
      if (newValue.text.length <= maxUnits) return newValue;

      final text = _truncateUtf16(newValue.text, maxUnits);
      final offset = newValue.selection.extentOffset
          .clamp(0, text.length)
          .toInt();
      return TextEditingValue(
        text: text,
        selection: TextSelection.collapsed(offset: offset),
      );
    });

String _truncateUtf16(String value, int maxUnits) {
  var units = 0;
  var end = 0;
  for (final rune in value.runes) {
    final runeUnits = rune > 0xFFFF ? 2 : 1;
    if (units + runeUnits > maxUnits) break;
    units += runeUnits;
    end += runeUnits;
  }
  return value.substring(0, end);
}

class StartupsPanel extends StatefulWidget {
  const StartupsPanel({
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
  State<StartupsPanel> createState() => _StartupsPanelState();
}

class _StartupsPanelState extends State<StartupsPanel> {
  String _query = '';
  String _statusFilter = '';

  @override
  Widget build(BuildContext context) {
    final rows = (widget.data['items'] as List).cast<Json>();
    final query = _query.trim().toLowerCase();
    final visible = rows
        .where((row) {
          final status = row['status'] as String;
          final matchesStatus =
              _statusFilter.isEmpty || status == _statusFilter;
          final matchesQuery =
              query.isEmpty ||
              [
                row['company'] as String,
                row['summary'] as String,
                row['notes'] as String,
                _statusLabel(status, _startupStatuses),
              ].any((value) => value.toLowerCase().contains(query));
          return matchesStatus && matchesQuery;
        })
        .toList(growable: false);

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Startups', style: Theme.of(context).textTheme.headlineSmall),
        const SizedBox(height: 4),
        Text(
          'Track promising teams, notes and your next step.',
          style: Theme.of(context).textTheme.bodySmall,
        ),
        if (!widget.writable) ...[
          const SizedBox(height: 12),
          const _ReadOnlyNotice(),
        ],
        const SizedBox(height: 14),
        TextField(
          key: const ValueKey('startup-search'),
          decoration: const InputDecoration(
            labelText: 'Search startups',
            hintText: 'Company, summary, notes or status',
            prefixIcon: Icon(Icons.search),
          ),
          onChanged: (value) => setState(() => _query = value),
        ),
        const SizedBox(height: 10),
        Wrap(
          spacing: 7,
          runSpacing: 4,
          children: [
            _FilterChip(
              label: 'All',
              selected: _statusFilter.isEmpty,
              onSelected: () => setState(() => _statusFilter = ''),
            ),
            for (final entry in _startupStatuses.entries)
              _FilterChip(
                label: entry.value,
                selected: _statusFilter == entry.key,
                onSelected: () => setState(() => _statusFilter = entry.key),
              ),
          ],
        ),
        const SizedBox(height: 14),
        if (visible.isEmpty)
          _RecordsEmptyState(
            title: rows.isEmpty ? 'No startups yet' : 'No matching startups',
            message: rows.isEmpty
                ? 'Startups you save will appear here.'
                : 'Try another search or status filter.',
            icon: Icons.business_outlined,
          )
        else
          for (final row in visible) ...[
            _StartupRecordCard(
              key: ValueKey('startup-${row['id']}'),
              row: row,
              writable: widget.writable,
              destructive: widget.destructive,
              submit: (payload) {
                final action = payload['action'];
                if (!widget.writable ||
                    (action == 'REMOVE' && !widget.destructive)) {
                  return;
                }
                widget.submit(payload);
              },
            ),
            const SizedBox(height: 10),
          ],
      ],
    );
  }
}

class _StartupRecordCard extends StatefulWidget {
  const _StartupRecordCard({
    super.key,
    required this.row,
    required this.writable,
    required this.destructive,
    required this.submit,
  });

  final Json row;
  final bool writable;
  final bool destructive;
  final ValueChanged<Json> submit;

  @override
  State<_StartupRecordCard> createState() => _StartupRecordCardState();
}

class _StartupRecordCardState extends State<_StartupRecordCard> {
  late final TextEditingController _notes;

  String get _id => widget.row['id'] as String;
  String get _company => widget.row['company'] as String;
  String get _summary => widget.row['summary'] as String;
  String get _status => widget.row['status'] as String;
  String get _savedNotes => widget.row['notes'] as String;

  @override
  void initState() {
    super.initState();
    _notes = TextEditingController(text: _savedNotes);
  }

  @override
  void didUpdateWidget(covariant _StartupRecordCard oldWidget) {
    super.didUpdateWidget(oldWidget);
    final oldSavedNotes = oldWidget.row['notes'] as String;
    if (oldSavedNotes != _savedNotes && _notes.text != _savedNotes) {
      _notes.value = TextEditingValue(
        text: _savedNotes,
        selection: TextSelection.collapsed(offset: _savedNotes.length),
      );
    }
  }

  @override
  void dispose() {
    _notes.dispose();
    super.dispose();
  }

  Future<void> _remove() async {
    if (!widget.writable || !widget.destructive) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Remove startup permanently?'),
        content: Text(
          '$_company will be permanently removed and excluded from future '
          'refreshes. It will not be brought back.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('startup-remove-confirm'),
            style: FilledButton.styleFrom(
              backgroundColor: Theme.of(context).colorScheme.error,
            ),
            onPressed: () => Navigator.of(context).pop(true),
            child: const Text('Remove permanently'),
          ),
        ],
      ),
    );
    if (confirmed == true && mounted && widget.writable && widget.destructive) {
      widget.submit({'action': 'REMOVE', 'id': _id, 'confirm': true});
    }
  }

  @override
  Widget build(BuildContext context) {
    final statuses = <String>[
      ..._startupStatuses.keys,
      if (!_startupStatuses.containsKey(_status)) _status,
    ];
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(_company, style: Theme.of(context).textTheme.titleMedium),
            if (_summary.trim().isNotEmpty) ...[
              const SizedBox(height: 4),
              Text(_summary),
            ],
            const SizedBox(height: 12),
            InputDecorator(
              decoration: const InputDecoration(labelText: 'Status'),
              child: DropdownButtonHideUnderline(
                child: DropdownButton<String>(
                  key: ValueKey('startup-status-$_id'),
                  value: _status,
                  isExpanded: true,
                  items: [
                    for (final status in statuses)
                      DropdownMenuItem(
                        value: status,
                        child: Text(
                          _statusLabel(status, _startupStatuses),
                          overflow: TextOverflow.ellipsis,
                        ),
                      ),
                  ],
                  onChanged: !widget.writable
                      ? null
                      : (status) {
                          if (status == null || status == _status) return;
                          widget.submit({
                            'action': 'STATUS',
                            'id': _id,
                            'status': status,
                          });
                        },
                ),
              ),
            ),
            const SizedBox(height: 10),
            TextField(
              key: ValueKey('startup-notes-$_id'),
              controller: _notes,
              readOnly: !widget.writable,
              minLines: 2,
              maxLines: 4,
              inputFormatters: [_utf16Limit(5000)],
              decoration: InputDecoration(
                labelText: 'Private notes',
                helperText: '${_notes.text.length}/5000 UTF-16 code units',
                alignLabelWithHint: true,
              ),
              onChanged: (_) => setState(() {}),
            ),
            const SizedBox(height: 4),
            Wrap(
              spacing: 8,
              runSpacing: 4,
              children: [
                TextButton.icon(
                  key: ValueKey('startup-save-notes-$_id'),
                  onPressed: !widget.writable
                      ? null
                      : () => widget.submit({
                          'action': 'NOTES',
                          'id': _id,
                          'notes': _truncateUtf16(_notes.text, 5000),
                        }),
                  icon: const Icon(Icons.save_outlined),
                  label: const Text('Save notes'),
                ),
                if (widget.destructive)
                  TextButton.icon(
                    key: ValueKey('startup-remove-$_id'),
                    onPressed: widget.writable ? _remove : null,
                    style: TextButton.styleFrom(
                      foregroundColor: Theme.of(context).colorScheme.error,
                    ),
                    icon: const Icon(Icons.delete_outline),
                    label: const Text('Remove permanently'),
                  ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

class ApplicationsPanel extends StatefulWidget {
  const ApplicationsPanel({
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
  State<ApplicationsPanel> createState() => _ApplicationsPanelState();
}

class _ApplicationsPanelState extends State<ApplicationsPanel> {
  String _query = '';
  String _visibility = 'active';
  String _statusFilter = '';

  @override
  Widget build(BuildContext context) {
    final rows = (widget.data['items'] as List).cast<Json>();
    final query = _query.trim().toLowerCase();
    final visible = rows
        .where((row) {
          final archived = row['archived'] as bool;
          final status = row['status'] as String;
          final matchesVisibility = switch (_visibility) {
            'active' => !archived,
            'archived' => archived,
            _ => true,
          };
          final matchesStatus =
              _statusFilter.isEmpty || status == _statusFilter;
          final matchesQuery =
              query.isEmpty ||
              [
                row['company'] as String,
                row['title'] as String,
                row['role'] as String,
                _statusLabel(status, _applicationStatuses),
              ].any((value) => value.toLowerCase().contains(query));
          return matchesVisibility && matchesStatus && matchesQuery;
        })
        .toList(growable: false);

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Applications', style: Theme.of(context).textTheme.headlineSmall),
        const SizedBox(height: 4),
        Text(
          'Search, filter and manage your tracked applications.',
          style: Theme.of(context).textTheme.bodySmall,
        ),
        if (!widget.writable) ...[
          const SizedBox(height: 12),
          const _ReadOnlyNotice(),
        ],
        const SizedBox(height: 14),
        TextField(
          key: const ValueKey('application-search'),
          decoration: const InputDecoration(
            labelText: 'Search applications',
            hintText: 'Company, title, role or status',
            prefixIcon: Icon(Icons.search),
          ),
          onChanged: (value) => setState(() => _query = value),
        ),
        const SizedBox(height: 10),
        Wrap(
          spacing: 7,
          runSpacing: 4,
          children: [
            for (final scope in const [
              ('all', 'All'),
              ('active', 'Active'),
              ('archived', 'Archived'),
            ])
              _FilterChip(
                label: scope.$2,
                selected: _visibility == scope.$1,
                onSelected: () => setState(() => _visibility = scope.$1),
                key: ValueKey('application-visibility-${scope.$1}'),
              ),
          ],
        ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 7,
          runSpacing: 4,
          children: [
            _FilterChip(
              label: 'Any status',
              selected: _statusFilter.isEmpty,
              onSelected: () => setState(() => _statusFilter = ''),
            ),
            for (final entry in _applicationStatuses.entries)
              _FilterChip(
                label: entry.value,
                selected: _statusFilter == entry.key,
                onSelected: () => setState(() => _statusFilter = entry.key),
              ),
          ],
        ),
        const SizedBox(height: 14),
        if (visible.isEmpty)
          _RecordsEmptyState(
            title: rows.isEmpty
                ? 'No applications yet'
                : 'No matching applications',
            message: rows.isEmpty
                ? 'Applications you track will appear here.'
                : 'Try another search or filter.',
            icon: Icons.work_outline,
          )
        else
          for (final row in visible) ...[
            _ApplicationRecordCard(
              key: ValueKey('application-${row['id']}'),
              row: row,
              writable: widget.writable,
              destructive: widget.destructive,
              submit: (payload) {
                final action = payload['action'];
                if (!widget.writable ||
                    (action == 'DELETE' && !widget.destructive)) {
                  return;
                }
                widget.submit(payload);
              },
            ),
            const SizedBox(height: 10),
          ],
      ],
    );
  }
}

class _ApplicationRecordCard extends StatelessWidget {
  const _ApplicationRecordCard({
    super.key,
    required this.row,
    required this.writable,
    required this.destructive,
    required this.submit,
  });

  final Json row;
  final bool writable;
  final bool destructive;
  final ValueChanged<Json> submit;

  String get _id => row['id'] as String;
  String get _company => row['company'] as String;
  String get _title => row['title'] as String;
  String get _role => row['role'] as String;
  String get _status => row['status'] as String;
  bool get _archived => row['archived'] as bool;
  String get _undoStatus => row['undoStatus'] as String;

  Future<void> _undo(BuildContext context) async {
    if (!writable || _archived || _undoStatus.isEmpty) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Undo the latest status change?'),
        content: Text(
          'Restore $_company to ${_statusLabel(_undoStatus, _applicationStatuses)}? '
          'Only the latest status change can be undone. If this reverses its '
          'first send, the sent date and sending method will be cleared, and '
          'the application will follow the current profile again.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: ValueKey('application-undo-confirm-$_id'),
            onPressed: () => Navigator.of(context).pop(true),
            child: const Text('Undo status'),
          ),
        ],
      ),
    );
    if (confirmed == true && context.mounted && writable && !_archived) {
      submit({'action': 'UNDO', 'id': _id, 'confirm': true});
    }
  }

  Future<void> _delete(BuildContext context) async {
    if (!writable || !destructive) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Delete application permanently?'),
        content: Text(
          'This will permanently delete the tracked application for '
          '$_company, including its documents, versions, messages, notes, '
          'interviews and status history. This action cannot be undone.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: ValueKey('application-delete-confirm-$_id'),
            style: FilledButton.styleFrom(
              backgroundColor: Theme.of(context).colorScheme.error,
            ),
            onPressed: () => Navigator.of(context).pop(true),
            child: const Text('Delete permanently'),
          ),
        ],
      ),
    );
    if (confirmed == true && context.mounted && writable && destructive) {
      submit({'action': 'DELETE', 'id': _id, 'confirm': true});
    }
  }

  @override
  Widget build(BuildContext context) {
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(_company, style: Theme.of(context).textTheme.titleMedium),
            const SizedBox(height: 3),
            Text(_title, style: Theme.of(context).textTheme.bodyLarge),
            if (_role.trim().isNotEmpty) ...[
              const SizedBox(height: 2),
              Text(_role, style: Theme.of(context).textTheme.bodySmall),
            ],
            const SizedBox(height: 10),
            Wrap(
              spacing: 7,
              runSpacing: 4,
              children: [
                Chip(
                  label: Text(_statusLabel(_status, _applicationStatuses)),
                  visualDensity: VisualDensity.compact,
                ),
                if (_archived)
                  const Chip(
                    label: Text('Archived'),
                    visualDensity: VisualDensity.compact,
                  ),
              ],
            ),
            const SizedBox(height: 4),
            Wrap(
              spacing: 7,
              runSpacing: 4,
              children: [
                TextButton.icon(
                  key: ValueKey('application-archive-$_id'),
                  onPressed: !writable
                      ? null
                      : () => submit({
                          'action': 'ARCHIVE',
                          'id': _id,
                          'archived': !_archived,
                        }),
                  icon: Icon(
                    _archived
                        ? Icons.unarchive_outlined
                        : Icons.archive_outlined,
                  ),
                  label: Text(_archived ? 'Restore' : 'Archive'),
                ),
                if (!_archived && _undoStatus.isNotEmpty)
                  TextButton.icon(
                    key: ValueKey('application-undo-$_id'),
                    onPressed: writable ? () => _undo(context) : null,
                    icon: const Icon(Icons.undo),
                    label: Text(
                      'Undo to ${_statusLabel(_undoStatus, _applicationStatuses)}',
                    ),
                  ),
                if (destructive)
                  TextButton.icon(
                    key: ValueKey('application-delete-$_id'),
                    onPressed: writable ? () => _delete(context) : null,
                    style: TextButton.styleFrom(
                      foregroundColor: Theme.of(context).colorScheme.error,
                    ),
                    icon: const Icon(Icons.delete_outline),
                    label: const Text('Delete'),
                  ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

class _FilterChip extends StatelessWidget {
  const _FilterChip({
    super.key,
    required this.label,
    required this.selected,
    required this.onSelected,
  });

  final String label;
  final bool selected;
  final VoidCallback onSelected;

  @override
  Widget build(BuildContext context) => ChoiceChip(
    label: Text(label),
    selected: selected,
    showCheckmark: false,
    onSelected: (_) => onSelected(),
  );
}

class _ReadOnlyNotice extends StatelessWidget {
  const _ReadOnlyNotice();

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(11),
      decoration: BoxDecoration(
        color: colors.surfaceContainerHighest,
        borderRadius: BorderRadius.circular(8),
      ),
      child: const Text(
        'Read-only access. Editing actions are disabled.',
        textAlign: TextAlign.start,
      ),
    );
  }
}

class _RecordsEmptyState extends StatelessWidget {
  const _RecordsEmptyState({
    required this.title,
    required this.message,
    required this.icon,
  });

  final String title;
  final String message;
  final IconData icon;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(vertical: 26, horizontal: 14),
    child: Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(icon, size: 30, color: Theme.of(context).colorScheme.outline),
        const SizedBox(height: 10),
        Text(
          title,
          style: Theme.of(context).textTheme.titleMedium,
          textAlign: TextAlign.center,
        ),
        const SizedBox(height: 4),
        Text(message, textAlign: TextAlign.center),
      ],
    ),
  );
}
