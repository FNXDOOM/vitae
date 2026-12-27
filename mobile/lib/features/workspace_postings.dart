import 'package:flutter/material.dart';

import '../data/live_api.dart';
import 'workspace_panel.dart';

enum _PostingFilter { all, open, unseen, saved, applied, dismissed, archived }

class _Posting {
  const _Posting({
    required this.fields,
    required this.id,
    required this.title,
    required this.company,
    required this.place,
    required this.source,
    required this.saved,
    required this.seen,
    required this.archived,
    required this.dismissed,
    required this.reason,
    required this.merged,
  });

  factory _Posting.fromJson(Json row, bool acrossProfiles) => _Posting(
    fields: acrossProfiles && row['bestFit'] is Json
        ? {...row, 'estimate': null, ...(row['bestFit'] as Json)}
        : row,
    id: _string(row, 'id'),
    title: _string(row, 'title'),
    company: _string(row, 'company'),
    place: _string(row, 'place'),
    source: _string(row, 'source'),
    saved: _boolean(row, 'saved'),
    seen: _boolean(row, 'seen'),
    archived: _boolean(row, 'archived'),
    dismissed: _boolean(row, 'dismissed'),
    reason: _string(row, 'reason'),
    merged: _integer(row, 'merged'),
  );

  final String id, title, company, place, source, reason;
  final bool saved, seen, archived, dismissed;
  final int merged;
  final Json fields;
  int number(String key) => _integer(fields, key);
  double get coverage =>
      number('total') == 0 ? -1 : number('covered') / number('total');
  List<String> list(String key) =>
      (fields[key] as List? ?? const []).whereType<String>().toList();

  static String _string(Json row, String key) =>
      row[key] is String ? row[key] as String : '';
  static bool _boolean(Json row, String key) =>
      row[key] is bool ? row[key] as bool : false;
  static int _integer(Json row, String key) =>
      row[key] is int ? row[key] as int : 0;
}

class _PostingSearch {
  const _PostingSearch({required this.id, required this.keywords});

  factory _PostingSearch.fromJson(Json row) => _PostingSearch(
    id: row['id'] is String ? row['id'] as String : '',
    keywords: row['keywords'] is String ? row['keywords'] as String : '',
  );

  final String id, keywords;
}

class PostingsPanel extends StatefulWidget {
  const PostingsPanel({
    super.key,
    this.openWebReading,
    required this.data,
    required this.writable,
    required this.destructive,
    required this.submit,
  });

  final Json data;
  final VoidCallback? openWebReading;
  final bool writable;
  final bool destructive;
  final ValueChanged<Json> submit;

  @override
  State<PostingsPanel> createState() => _PostingsPanelState();
}

class _PostingsPanelState extends State<PostingsPanel> {
  final Map<String, TextEditingController> _reasonControllers = {};
  final Set<String> _editingReasons = {};
  final _addFormKey = GlobalKey<FormState>();
  final _pasteFormKey = GlobalKey<FormState>();
  final _title = TextEditingController();
  final _company = TextEditingController();
  final _url = TextEditingController();
  final _place = TextEditingController();
  final _salary = TextEditingController();
  final _description = TextEditingController();
  final _pasteTitle = TextEditingController();
  final _pasteCompany = TextEditingController();
  final _pasteUrl = TextEditingController();
  final _pastePlace = TextEditingController();
  final _pasteSalary = TextEditingController();
  final _pasteDescription = TextEditingController();
  final _pasteMode = TextEditingController();

  String _query = '';
  String portal = '', found = '', currency = '';
  Set<String> combined = {};
  int days = 0, pay = 0, estimate = 0;
  double coverage = 0;
  bool best = true;
  bool acrossProfiles = false;
  int page = 0;
  static const pageSize = 50;
  _PostingFilter _filter = _PostingFilter.all;
  bool _showAddForm = false, _showPasteForm = false;

  @override
  void dispose() {
    for (final controller in _reasonControllers.values) {
      controller.dispose();
    }
    _title.dispose();
    _company.dispose();
    _url.dispose();
    _place.dispose();
    _salary.dispose();
    _description.dispose();
    _pasteTitle.dispose();
    _pasteCompany.dispose();
    _pasteUrl.dispose();
    _pastePlace.dispose();
    _pasteSalary.dispose();
    _pasteDescription.dispose();
    _pasteMode.dispose();
    super.dispose();
  }

  List<Json> _jsonRows(String key) {
    final value = widget.data[key];
    if (value is! List) return const [];
    return [
      for (final row in value)
        if (row is Map) row.cast<String, dynamic>(),
    ];
  }

  List<_Posting> get _postings => [
    for (final row in _jsonRows('items'))
      if (_Posting._string(row, 'id').isNotEmpty)
        _Posting.fromJson(row, acrossProfiles),
  ];

  List<_PostingSearch> get _searches => [
    for (final row in _jsonRows('searches'))
      if (_PostingSearch.fromJson(row).id.isNotEmpty)
        _PostingSearch.fromJson(row),
  ];

  List<_Posting> _filterPostings(List<_Posting> postings) {
    final query = _query.trim().toLowerCase();
    final order = {for (final (index, p) in postings.indexed) p.id: index};
    if (found.isNotEmpty && found != '@agent' && combined.isEmpty) {
      for (final p in postings) {
        final i = p.list('finds').indexOf(found);
        final ranks = p.fields['findOrder'];
        if (i >= 0 && ranks is List && i < ranks.length) {
          order[p.id] = ranks[i] as int;
        }
      }
    }
    final agentSearches = {
      for (final s in _jsonRows('searches'))
        if (s['agent'] == true) s['id'],
    };
    final threshold = DateTime.now().toUtc().subtract(Duration(days: days));
    final filtered = postings.where((posting) {
      final row = posting.fields;
      if (portal.isNotEmpty &&
          posting.source != portal &&
          !posting.list('sources').contains(portal)) {
        return false;
      }
      if (found.isNotEmpty &&
          !posting
              .list('finds')
              .any(
                (id) => found == '@agent'
                    ? agentSearches.contains(id)
                    : combined.isEmpty
                    ? id == found
                    : combined.contains(id),
              )) {
        return false;
      }
      if (days != 0) {
        final posted = DateTime.tryParse(row['postedAt'] as String? ?? '');
        if (posted == null || posted.isBefore(threshold)) return false;
      }
      if (coverage > 0 && posting.coverage < coverage ||
          posting.number('estimate') < estimate) {
        return false;
      }
      final code = row['currency'] as String? ?? '';
      if (pay > 0 &&
          row['pay'] != null &&
          (currency.isEmpty || code.isEmpty || code == currency) &&
          posting.number('pay') < pay) {
        return false;
      }
      final textMatches =
          query.isEmpty ||
          [
            posting.title,
            posting.company,
            posting.place,
            posting.source,
            posting.reason,
          ].any((value) => value.toLowerCase().contains(query));
      final stateMatches = switch (_filter) {
        _PostingFilter.all => true,
        _PostingFilter.open => !posting.archived && !posting.dismissed,
        _PostingFilter.applied =>
          row['applied'] == true && !posting.archived && !posting.dismissed,
        _PostingFilter.unseen =>
          !posting.seen && !posting.archived && !posting.dismissed,
        _PostingFilter.saved => posting.saved && !posting.archived,
        _PostingFilter.dismissed => posting.dismissed && !posting.archived,
        _PostingFilter.archived => posting.archived,
      };
      return textMatches && stateMatches;
    }).toList();
    filtered.sort((a, b) {
      if (best) {
        final share = b.coverage.compareTo(a.coverage);
        if (share != 0) return share;
        final missing = a.number('missing').compareTo(b.number('missing'));
        if (missing != 0) return missing;
      }
      if (_filter == _PostingFilter.saved ||
          _filter == _PostingFilter.dismissed) {
        final key = _filter == _PostingFilter.saved ? 'savedAt' : 'dismissedAt';
        final when = (b.fields[key] as String? ?? '').compareTo(
          a.fields[key] as String? ?? '',
        );
        if (when != 0) return when;
      }
      return order[a.id]!.compareTo(order[b.id]!);
    });
    return filtered;
  }

  Widget choice<T>(
    String label,
    T value,
    Map<T, String> options,
    ValueChanged<T> update,
  ) => DropdownButtonFormField<T>(
    isExpanded: true,
    decoration: InputDecoration(labelText: label),
    initialValue: value,
    items: [
      for (final e in options.entries)
        DropdownMenuItem(
          value: e.key,
          child: Text(e.value, overflow: TextOverflow.ellipsis),
        ),
    ],
    onChanged: (v) {
      if (v != null) {
        setState(() {
          page = 0;
          update(v);
        });
      }
    },
  );

  Future<void> combineSearches() async {
    final searches = _searches;
    final selected = {
      for (final search in searches)
        if (combined.contains(search.id) || search.id == found) search.id,
    };
    final apply = await showDialog<bool>(
      context: context,
      builder: (context) => StatefulBuilder(
        builder: (context, refresh) => AlertDialog(
          title: const Text('Found by any of these searches'),
          content: SizedBox(
            width: 360,
            child: ListView.builder(
              shrinkWrap: true,
              itemCount: searches.length,
              itemBuilder: (_, i) {
                final search = searches[i];
                return CheckboxListTile(
                  key: ValueKey('include-search-${search.id}'),
                  title: Text(search.keywords),
                  value: selected.contains(search.id),
                  onChanged: (checked) => refresh(() {
                    if (checked == true) {
                      selected.add(search.id);
                    } else {
                      selected.remove(search.id);
                    }
                  }),
                );
              },
            ),
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: selected.isEmpty
                  ? null
                  : () => Navigator.pop(context, true),
              child: const Text('Apply filters'),
            ),
          ],
        ),
      ),
    );
    if (!mounted || apply != true) return;
    setState(() {
      page = 0;
      found = selected.length == 1 ? selected.single : '@group';
      combined = selected.length == 1 ? {} : selected;
    });
  }

  Widget filters(List<_Posting> items) {
    final portals = {
      for (final p in items) ...[p.source, ...p.list('sources')],
    }..remove('');
    final currencies = {
      for (final p in items)
        if (p.fields['currency'] is String) p.fields['currency'] as String,
    }..remove('');
    return ExpansionTile(
      title: const Text('Sort and filter'),
      children: [
        choice('Sort by', best, const {
          true: 'Best fit',
          false: 'Most recent',
        }, (v) => best = v),
        if (items.any((p) => p.fields['bestFit'] != null))
          choice('Compare fit using', acrossProfiles, const {
            false: 'Selected profile',
            true: 'Best across profiles',
          }, (v) => acrossProfiles = v),
        choice('Portal', portal, {
          '': 'All portals',
          if (portal.isNotEmpty) portal: portal,
          for (final p in portals) p: p,
        }, (v) => portal = v),
        choice(
          'Found by',
          found,
          {
            '': 'All searches',
            '@agent': 'Job agent',
            if (combined.isNotEmpty)
              '@group': '${combined.length} searches'
            else if (found.isNotEmpty && found != '@agent')
              found: 'Removed search',
            for (final s in _searches) s.id: s.keywords,
          },
          (v) {
            found = v;
            if (v != '@group') combined = {};
          },
        ),
        if (_searches.length > 1 || combined.isNotEmpty)
          TextButton(
            onPressed: combineSearches,
            child: const Text('Combine searches'),
          ),
        choice('Posted within', days, const {
          0: 'Any time',
          1: 'One day',
          3: 'Three days',
          7: 'One week',
          30: 'One month',
        }, (v) => days = v),
        choice<double>('Requirements covered', coverage, {
          0: 'Any',
          0.5: 'At least half',
          2 / 3: 'At least two thirds',
          1: 'All',
        }, (v) => coverage = v),
        choice('Minimum fit estimate', estimate, {
          0: 'Any',
          for (final i in [50, 60, 70, 80, 90]) i: '$i%',
        }, (v) => estimate = v),
        choice('Minimum annual salary', pay, {
          0: 'Any',
          for (final i in [30, 40, 50, 60, 70, 80, 100, 120, 150])
            i * 1000: '${i}000',
        }, (v) => pay = v),
        choice('Compare salaries in', currency, {
          '': 'Any currency',
          if (currency.isNotEmpty) currency: currency,
          for (final c in currencies) c: c,
        }, (v) => currency = v),
        const Text(
          'Postings with unknown pay or a different currency stay visible.',
        ),
      ],
    );
  }

  TextEditingController _reasonController(_Posting posting) =>
      _reasonControllers.putIfAbsent(
        posting.id,
        () => TextEditingController(text: posting.reason),
      );

  bool get _canDestructivelyChange => widget.writable && widget.destructive;

  String? _urlValidationError(String value) {
    final trimmed = value.trim();
    if (trimmed.isEmpty) return null;
    final hasScheme = RegExp(r'^[a-zA-Z][a-zA-Z0-9+.-]*:').hasMatch(trimmed);
    final candidate = hasScheme ? trimmed : 'https://$trimmed';
    final uri = Uri.tryParse(candidate);
    if (uri == null ||
        !const {'http', 'https'}.contains(uri.scheme.toLowerCase()) ||
        uri.host.isEmpty ||
        trimmed.contains(RegExp(r'\s'))) {
      return "That link isn't a web address.";
    }
    return null;
  }

  String? _validateIdentity(String? _) {
    if (_title.text.trim().isEmpty && _company.text.trim().isEmpty) {
      return 'Give the title or the company.';
    }
    return null;
  }

  String? _validatePastedDescription(String? value) {
    if ((value ?? '').trim().isEmpty) return 'Paste the posting text first.';
    if ((value?.length ?? 0) > 100000) {
      return 'Use 100,000 characters or fewer.';
    }
    return null;
  }

  Future<void> _removeFilteredArchive(List<String> ids) async {
    if (!_canDestructivelyChange || ids.isEmpty || ids.length > 500) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text(
          ids.length == 1
              ? 'Remove the archived posting?'
              : 'Remove ${ids.length} archived postings?',
        ),
        content: const Text(
          'This removes these postings for good. No search will bring them '
          'back. Saved postings and applications are not touched.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.of(context).pop(true),
            child: const Text('Remove postings'),
          ),
        ],
      ),
    );
    if (confirmed == true && mounted && _canDestructivelyChange) {
      widget.submit({'action': 'REMOVE', 'ids': ids, 'confirm': true});
    }
  }

  Future<void> _deleteSearch(_PostingSearch search) async {
    if (!_canDestructivelyChange) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Delete this search?'),
        content: const Text(
          'This removes the search and its links to postings. '
          'Postings already saved stay in Saved. This cannot be undone.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.of(context).pop(true),
            child: const Text('Delete search'),
          ),
        ],
      ),
    );
    if (confirmed == true && mounted && _canDestructivelyChange) {
      widget.submit({
        'action': 'DELETE_SEARCH',
        'id': search.id,
        'confirm': true,
      });
    }
  }

  void _addPosition() {
    if (!widget.writable || !(_addFormKey.currentState?.validate() ?? false)) {
      return;
    }
    widget.submit({
      'action': 'ADD',
      'title': _title.text.trim(),
      'company': _company.text.trim(),
      'url': _url.text.trim(),
      'place': _place.text.trim(),
      'salary': _salary.text.trim(),
      'description': _description.text,
    });
  }

  void _pasteForLater() {
    if (!widget.writable ||
        !(_pasteFormKey.currentState?.validate() ?? false)) {
      return;
    }
    widget.submit({
      'action': 'PASTE',
      'title': _pasteTitle.text.trim(),
      'company': _pasteCompany.text.trim(),
      'place': _pastePlace.text.trim(),
      'salary': _pasteSalary.text.trim(),
      'url': _pasteUrl.text.trim(),
      'description': _pasteDescription.text,
      'mode': _pasteMode.text.trim(),
    });
  }

  Widget _reasonControl(_Posting posting) {
    if (!_editingReasons.contains(posting.id)) {
      return Wrap(
        crossAxisAlignment: WrapCrossAlignment.center,
        spacing: 4,
        children: [
          Text(
            posting.reason.isEmpty
                ? 'No reason given.'
                : 'Reason: ${posting.reason}',
          ),
          if (widget.writable)
            TextButton(
              key: ValueKey('edit-reason-${posting.id}'),
              onPressed: () {
                _reasonController(posting);
                setState(() => _editingReasons.add(posting.id));
              },
              child: Text(
                posting.reason.isEmpty ? 'Add reason' : 'Change reason',
              ),
            ),
        ],
      );
    }

    final controller = _reasonController(posting);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        TextField(
          key: ValueKey('reason-${posting.id}'),
          controller: controller,
          enabled: widget.writable,
          maxLength: 1000,
          minLines: 1,
          maxLines: 3,
          decoration: const InputDecoration(
            labelText: 'Why you dismissed it',
            hintText: 'Leave empty to remove the reason.',
          ),
        ),
        Align(
          alignment: Alignment.centerLeft,
          child: Wrap(
            spacing: 8,
            children: [
              FilledButton.tonal(
                key: ValueKey('save-reason-${posting.id}'),
                onPressed: widget.writable && controller.text.length <= 1000
                    ? () => widget.submit({
                        'action': 'REASON',
                        'id': posting.id,
                        'reason': controller.text,
                      })
                    : null,
                child: const Text('Save reason'),
              ),
              TextButton(
                onPressed: () {
                  setState(() => _editingReasons.remove(posting.id));
                },
                child: const Text('Cancel'),
              ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _postingCard(_Posting posting) {
    final details = [
      posting.company,
      posting.place,
      posting.source,
      if (posting.fields['salary'] is String)
        posting.fields['salary'] as String,
      if (posting.number('total') > 0)
        '${posting.number("covered")}/${posting.number("total")} requirements covered',
      if (posting.fields['estimate'] != null)
        '${posting.number("estimate")}% fit estimate',
    ].where((value) => value.isNotEmpty).join(' · ');

    return Card(
      key: ValueKey('posting-${posting.id}'),
      margin: const EdgeInsets.only(bottom: 12),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              posting.title.isEmpty ? 'Untitled posting' : posting.title,
              style: Theme.of(context).textTheme.titleLarge,
            ),
            if (details.isNotEmpty) ...[
              const SizedBox(height: 4),
              Text(details),
            ],
            const SizedBox(height: 8),
            Wrap(
              spacing: 6,
              runSpacing: 4,
              children: [
                if (posting.saved) const Chip(label: Text('Saved')),
                if (posting.dismissed) const Chip(label: Text('Dismissed')),
                if (posting.archived) const Chip(label: Text('In archive')),
                if (!posting.seen) const Chip(label: Text('New')),
                if (posting.merged > 1)
                  Chip(label: Text('Also found ${posting.merged - 1} times')),
              ],
            ),
            if (posting.dismissed) ...[
              const SizedBox(height: 4),
              _reasonControl(posting),
            ],
            if (widget.writable) ...[
              const SizedBox(height: 8),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  if (!posting.seen)
                    TextButton(
                      key: ValueKey('seen-${posting.id}'),
                      onPressed: () => widget.submit({
                        'action': 'SEEN',
                        'ids': [posting.id],
                      }),
                      child: const Text('Mark seen'),
                    ),
                  if (posting.archived)
                    TextButton(
                      key: ValueKey('move-back-${posting.id}'),
                      onPressed: () => widget.submit({
                        'action': 'MOVE_BACK',
                        'ids': [posting.id],
                      }),
                      child: const Text('Move back'),
                    )
                  else if (posting.dismissed) ...[
                    OutlinedButton(
                      key: ValueKey('restore-positions-${posting.id}'),
                      onPressed: () => widget.submit({
                        'action': 'RESTORE',
                        'id': posting.id,
                        'saved': false,
                      }),
                      child: const Text('Restore to Positions'),
                    ),
                    OutlinedButton(
                      key: ValueKey('restore-saved-${posting.id}'),
                      onPressed: () => widget.submit({
                        'action': 'RESTORE',
                        'id': posting.id,
                        'saved': true,
                      }),
                      child: const Text('Restore to Saved'),
                    ),
                  ] else ...[
                    if (!posting.saved)
                      FilledButton.tonal(
                        key: ValueKey('save-${posting.id}'),
                        onPressed: () =>
                            widget.submit({'action': 'SAVE', 'id': posting.id}),
                        child: const Text('Save'),
                      ),
                    OutlinedButton(
                      key: ValueKey('dismiss-${posting.id}'),
                      onPressed: () => widget.submit({
                        'action': 'DISMISS',
                        'id': posting.id,
                      }),
                      child: const Text('Dismiss'),
                    ),
                  ],
                  if (posting.merged > 1)
                    TextButton(
                      key: ValueKey('split-${posting.id}'),
                      onPressed: () =>
                          widget.submit({'action': 'SPLIT', 'id': posting.id}),
                      child: const Text('Show separately'),
                    ),
                ],
              ),
            ],
          ],
        ),
      ),
    );
  }

  Widget _addPositionForm() => Form(
    key: _addFormKey,
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const Text('Add a position manually to Saved.'),
        TextFormField(
          key: const ValueKey('add-title'),
          controller: _title,
          maxLength: 500,
          validator: _validateIdentity,
          decoration: const InputDecoration(labelText: 'Title'),
        ),
        TextFormField(
          key: const ValueKey('add-company'),
          controller: _company,
          maxLength: 300,
          validator: _validateIdentity,
          decoration: const InputDecoration(labelText: 'Company'),
        ),
        TextFormField(
          key: const ValueKey('add-url'),
          controller: _url,
          keyboardType: TextInputType.url,
          maxLength: 2000,
          validator: (value) {
            if ((value?.length ?? 0) > 2000) {
              return 'Use 2000 characters or fewer.';
            }
            return _urlValidationError(value ?? '');
          },
          decoration: const InputDecoration(
            labelText: 'Posting link',
            hintText: 'https://example.com/job',
          ),
        ),
        TextFormField(
          key: const ValueKey('add-place'),
          controller: _place,
          maxLength: 300,
          decoration: const InputDecoration(labelText: 'Place'),
        ),
        TextFormField(
          key: const ValueKey('add-salary'),
          controller: _salary,
          maxLength: 200,
          decoration: const InputDecoration(labelText: 'Salary'),
        ),
        TextFormField(
          key: const ValueKey('add-description'),
          controller: _description,
          maxLength: 100000,
          minLines: 3,
          maxLines: 8,
          decoration: const InputDecoration(labelText: 'Description'),
        ),
        const SizedBox(height: 8),
        FilledButton(
          key: const ValueKey('add-position-submit'),
          onPressed: widget.writable ? _addPosition : null,
          child: const Text('Add position'),
        ),
      ],
    ),
  );

  Widget _pasteForm() => Form(
    key: _pasteFormKey,
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const Text(
          'This saves the pasted text as a posting only. It is not sent to an '
          'AI or scoring provider. Pasted text deduplicates by description.',
        ),
        if (widget.openWebReading != null) ...[
          const Text(
            'To keep a score from a web reading, save it from New application in your browser. Text entered here stays on this screen.',
          ),
          TextButton.icon(
            onPressed: widget.openWebReading,
            icon: const Icon(Icons.open_in_new),
            label: const Text('Open New application in browser'),
          ),
        ],
        TextFormField(
          key: const ValueKey('paste-title'),
          controller: _pasteTitle,
          maxLength: 500,
          decoration: const InputDecoration(labelText: 'Title (optional)'),
        ),
        TextFormField(
          key: const ValueKey('paste-company'),
          controller: _pasteCompany,
          maxLength: 300,
          decoration: const InputDecoration(labelText: 'Company (optional)'),
        ),
        TextFormField(
          key: const ValueKey('paste-url'),
          controller: _pasteUrl,
          keyboardType: TextInputType.url,
          maxLength: 2000,
          validator: (value) {
            if ((value?.length ?? 0) > 2000) {
              return 'Use 2000 characters or fewer.';
            }
            return _urlValidationError(value ?? '');
          },
          decoration: const InputDecoration(
            labelText: 'Posting link (optional)',
            hintText: 'https://example.com/job',
          ),
        ),
        TextFormField(
          key: const ValueKey('paste-place'),
          controller: _pastePlace,
          maxLength: 300,
          decoration: const InputDecoration(labelText: 'Place (optional)'),
        ),
        TextFormField(
          key: const ValueKey('paste-salary'),
          controller: _pasteSalary,
          maxLength: 200,
          decoration: const InputDecoration(labelText: 'Salary (optional)'),
        ),
        TextFormField(
          key: const ValueKey('paste-mode'),
          controller: _pasteMode,
          maxLength: 200,
          decoration: const InputDecoration(labelText: 'Mode (optional)'),
        ),
        TextFormField(
          key: const ValueKey('paste-description'),
          controller: _pasteDescription,
          maxLength: 100000,
          minLines: 4,
          maxLines: 10,
          validator: _validatePastedDescription,
          decoration: const InputDecoration(
            labelText: 'Pasted posting text',
            hintText: 'Paste the posting here.',
          ),
        ),
        const SizedBox(height: 8),
        FilledButton(
          key: const ValueKey('paste-position-submit'),
          onPressed: widget.writable ? _pasteForLater : null,
          child: const Text('Save pasted posting'),
        ),
      ],
    ),
  );

  @override
  Widget build(BuildContext context) {
    final items = _postings;
    final filtered = _filterPostings(items);
    final lastPage = filtered.isEmpty ? 0 : (filtered.length - 1) ~/ pageSize;
    final currentPage = page.clamp(0, lastPage);
    final unseenIds = filtered
        .where((posting) => !posting.seen)
        .map((posting) => posting.id)
        .toList(growable: false);
    final archivedIds = filtered
        .where((posting) => posting.archived)
        .map((posting) => posting.id)
        .toList(growable: false);

    return WorkspacePanel(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 28),
      children: [
        Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('Postings', style: Theme.of(context).textTheme.headlineMedium),
            const SizedBox(height: 4),
            Text('${filtered.length} matching postings'),
            const SizedBox(height: 16),
            TextField(
              key: const ValueKey('postings-filter'),
              decoration: const InputDecoration(
                labelText: 'Filter postings',
                hintText: 'Title, company, place, source, or reason',
                prefixIcon: Icon(Icons.search),
              ),
              onChanged: (value) => setState(() {
                page = 0;
                _query = value;
              }),
            ),
            const SizedBox(height: 10),
            Wrap(
              spacing: 8,
              runSpacing: 4,
              children: [
                for (final entry in const [
                  (_PostingFilter.all, 'All'),
                  (_PostingFilter.open, 'Open'),
                  (_PostingFilter.applied, 'Applied'),
                  (_PostingFilter.unseen, 'New'),
                  (_PostingFilter.saved, 'Saved'),
                  (_PostingFilter.dismissed, 'Dismissed'),
                  (_PostingFilter.archived, 'Archive'),
                ])
                  ChoiceChip(
                    key: ValueKey('postings-filter-${entry.$1.name}'),
                    label: Text(entry.$2),
                    selected: _filter == entry.$1,
                    onSelected: (_) => setState(() {
                      page = 0;
                      _filter = entry.$1;
                    }),
                  ),
              ],
            ),
            if (items.any((p) => p.fields.containsKey('sources')))
              filters(items),
            if (widget.writable && unseenIds.isNotEmpty) ...[
              const SizedBox(height: 8),
              Wrap(
                crossAxisAlignment: WrapCrossAlignment.center,
                spacing: 8,
                runSpacing: 4,
                children: [
                  OutlinedButton(
                    key: const ValueKey('postings-mark-filtered-seen'),
                    onPressed: unseenIds.length <= 500
                        ? () => widget.submit({
                            'action': 'SEEN',
                            'ids': unseenIds,
                          })
                        : null,
                    child: Text('Mark ${unseenIds.length} filtered as seen'),
                  ),
                  if (unseenIds.length > 500)
                    const Text('Narrow the filter to 500 postings or fewer.'),
                ],
              ),
            ],
            if (widget.writable && archivedIds.isNotEmpty) ...[
              const SizedBox(height: 8),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  OutlinedButton(
                    key: const ValueKey('postings-move-filtered-back'),
                    onPressed: archivedIds.length <= 500
                        ? () => widget.submit({
                            'action': 'MOVE_BACK',
                            'ids': archivedIds,
                          })
                        : null,
                    child: Text('Move ${archivedIds.length} filtered back'),
                  ),
                  if (_canDestructivelyChange)
                    FilledButton.tonal(
                      key: const ValueKey('postings-remove-filtered'),
                      onPressed: archivedIds.length <= 500
                          ? () => _removeFilteredArchive(archivedIds)
                          : null,
                      child: Text(
                        'Remove ${archivedIds.length} filtered from Archive',
                      ),
                    ),
                  if (archivedIds.length > 500)
                    const Text('Narrow the filter to 500 postings or fewer.'),
                ],
              ),
            ],
            const SizedBox(height: 12),
            if (lastPage > 0)
              Wrap(
                spacing: 8,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  TextButton(
                    onPressed: currentPage == 0
                        ? null
                        : () => setState(() => page = currentPage - 1),
                    child: const Text('Previous 50'),
                  ),
                  Text('Page ${currentPage + 1} of ${lastPage + 1}'),
                  TextButton(
                    onPressed: currentPage == lastPage
                        ? null
                        : () => setState(() => page = currentPage + 1),
                    child: const Text('Next 50'),
                  ),
                ],
              ),
            if (filtered.isEmpty)
              const Padding(
                padding: EdgeInsets.symmetric(vertical: 20),
                child: Text('No postings match these filters.'),
              )
            else
              for (final posting
                  in filtered.skip(currentPage * pageSize).take(pageSize))
                _postingCard(posting),
            const SizedBox(height: 8),
            Text(
              'Saved searches',
              style: Theme.of(context).textTheme.titleLarge,
            ),
            const SizedBox(height: 8),
            if (_searches.isEmpty)
              const Text('No saved searches.')
            else
              for (final search in _searches)
                Card(
                  key: ValueKey('search-${search.id}'),
                  margin: const EdgeInsets.only(bottom: 8),
                  child: Padding(
                    padding: const EdgeInsets.all(12),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          search.keywords.isEmpty
                              ? 'Untitled search'
                              : search.keywords,
                        ),
                        if (_canDestructivelyChange)
                          Align(
                            alignment: Alignment.centerLeft,
                            child: TextButton(
                              key: ValueKey('delete-search-${search.id}'),
                              onPressed: () => _deleteSearch(search),
                              child: const Text('Delete search'),
                            ),
                          ),
                      ],
                    ),
                  ),
                ),
            if (widget.writable) ...[
              const SizedBox(height: 12),
              TextButton.icon(
                key: const ValueKey('toggle-add-position'),
                onPressed: () => setState(() => _showAddForm = !_showAddForm),
                icon: Icon(
                  _showAddForm ? Icons.close : Icons.add_circle_outline,
                ),
                label: Text(
                  _showAddForm ? 'Cancel adding a position' : 'Add a position',
                ),
              ),
              if (_showAddForm) _addPositionForm(),
              const SizedBox(height: 8),
              TextButton.icon(
                key: const ValueKey('toggle-paste-position'),
                onPressed: () =>
                    setState(() => _showPasteForm = !_showPasteForm),
                icon: Icon(
                  _showPasteForm ? Icons.close : Icons.content_paste_outlined,
                ),
                label: Text(
                  _showPasteForm ? 'Cancel pasted posting' : 'Paste for later',
                ),
              ),
              if (_showPasteForm) _pasteForm(),
            ],
          ],
        ),
      ],
    );
  }
}
