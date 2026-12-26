import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';

import '../data/live_api.dart';
import '../data/workplace_countries.dart';

const _workModes = <String, String>{
  'ONSITE': 'On-site',
  'HYBRID': 'Hybrid',
  'REMOTE': 'Remote',
};
const _radiiKm = [10, 25, 50, 100, 200];
const _remoteOpenTo = <String, String>{
  'country': 'Employers in my country',
  'countries': 'Employers in these countries',
  'anywhere': 'Employers anywhere',
};

/// Standalone editor for a profile's workplace preferences.
///
/// Push this page with `Navigator.push<Json>`; it pops a complete validated
/// workplace map when Save workplace is pressed, or `null` when cancelled.
class WorkplaceForm extends StatefulWidget {
  const WorkplaceForm({
    super.key,
    required this.initial,
    required this.writable,
  });

  final Json initial;
  final bool writable;

  @override
  State<WorkplaceForm> createState() => _WorkplaceFormState();
}

class _WorkplaceFormState extends State<WorkplaceForm> {
  final _formKey = GlobalKey<FormState>();
  late final Json _initial;
  late Json _draft;
  late final TextEditingController _otherPlacesController;
  late final TextEditingController _relocatePlacesController;
  bool _allowPop = false;
  bool _confirmingExit = false;
  String? _submitError;

  bool get _hasChanges =>
      jsonEncode(_draft) != jsonEncode(_initial) ||
      _otherPlacesController.text !=
          (_initial['otherPlaces'] as List<String>).join('\n') ||
      _relocatePlacesController.text !=
          (_initial['relocatePlaces'] as List<String>).join('\n');

  List<String> get _modes => List<String>.from(_draft['modes'] as List);
  List<String> get _remoteCountries =>
      List<String>.from(_draft['remoteCountries'] as List);
  bool get _local => _modes.contains('ONSITE') || _modes.contains('HYBRID');

  @override
  void initState() {
    super.initState();
    // LiveProfileTarget validates the response. Copy decoded JSON lists
    // into typed lists without applying another set of defaults.
    _initial = _copyWorkplace(widget.initial);
    _draft = _copyWorkplace(_initial);
    _otherPlacesController = TextEditingController(
      text: (_initial['otherPlaces'] as List<String>).join('\n'),
    );
    _relocatePlacesController = TextEditingController(
      text: (_initial['relocatePlaces'] as List<String>).join('\n'),
    );
  }

  @override
  void dispose() {
    _otherPlacesController.dispose();
    _relocatePlacesController.dispose();
    super.dispose();
  }

  void _update(Json changes) {
    setState(() {
      _draft = {..._draft, ...changes};
      _submitError = null;
    });
  }

  void _toggleMode(String mode, bool selected) {
    final modes = _modes.toSet();
    if (selected) {
      modes.add(mode);
    } else {
      modes.remove(mode);
    }
    _update({'modes': _workModes.keys.where(modes.contains).toList()});
  }

  void _onPlacesChanged() {
    setState(() => _submitError = null);
  }

  _PlacesResult _places(String field, String text) {
    final original = _initial[field] as List<String>;
    // An older client may have stored semicolons or line breaks inside a
    // single place. Only split and deduplicate when the user edits the list.
    return text == original.join('\n')
        ? _PlacesResult(original, null)
        : _parsePlaces(text);
  }

  void _save() {
    if (!widget.writable || _allowPop) return;

    final formValid = _formKey.currentState?.validate() ?? false;
    final otherPlaces = _places('otherPlaces', _otherPlacesController.text);
    final relocatePlaces = _places(
      'relocatePlaces',
      _relocatePlacesController.text,
    );
    final modes = _modes;
    if (!formValid || modes.isEmpty) {
      setState(() {});
      return;
    }

    final hiddenPlaceErrors = <String>[];
    if (!_local && otherPlaces.error != null) {
      hiddenPlaceErrors.add(
        'Select On-site or Hybrid to fix the other cities or countries list.',
      );
    }
    if (_draft['relocate'] != true && relocatePlaces.error != null) {
      hiddenPlaceErrors.add(
        'Choose to move to fix the relocation places list.',
      );
    }
    if (hiddenPlaceErrors.isNotEmpty) {
      setState(() => _submitError = hiddenPlaceErrors.join(' '));
      return;
    }

    _pop({
      'modes': modes,
      'radiusKm': _draft['radiusKm'],
      'otherPlaces': otherPlaces.places,
      'remoteOpenTo': _draft['remoteOpenTo'],
      'remoteCountries': _remoteCountries,
      'relocate': _draft['relocate'],
      'relocatePlaces': relocatePlaces.places,
    });
  }

  Future<void> _cancel() async {
    if (_allowPop) return;
    if (!widget.writable || !_hasChanges) {
      _pop();
      return;
    }
    await _handlePop(false);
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
        content: const Text('Your unsaved workplace edits will be lost.'),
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

  void _pop([Json? result]) {
    if (_allowPop) return;
    setState(() => _allowPop = true);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) Navigator.of(context).pop<Json>(result);
    });
  }

  @override
  Widget build(BuildContext context) {
    final local = _local;
    final relocate = _draft['relocate'] == true;
    final modesError = _modes.isEmpty
        ? 'Choose at least one way of working.'
        : null;

    return PopScope<Json>(
      canPop: !widget.writable || !_hasChanges || _allowPop,
      onPopInvokedWithResult: (didPop, _) => unawaited(_handlePop(didPop)),
      child: Scaffold(
        appBar: AppBar(title: const Text('Workplace')),
        bottomNavigationBar: widget.writable
            ? SafeArea(
                top: false,
                child: Padding(
                  padding: const EdgeInsets.fromLTRB(16, 8, 16, 12),
                  child: Row(
                    children: [
                      OutlinedButton(
                        onPressed: _allowPop
                            ? null
                            : () => unawaited(_cancel()),
                        child: const Text('Cancel'),
                      ),
                      const SizedBox(width: 12),
                      Expanded(
                        child: FilledButton(
                          onPressed: _allowPop ? null : _save,
                          child: const Text('Save workplace'),
                        ),
                      ),
                    ],
                  ),
                ),
              )
            : null,
        body: SafeArea(
          child: Form(
            key: _formKey,
            child: SingleChildScrollView(
              padding: const EdgeInsets.fromLTRB(20, 12, 20, 24),
              child: Align(
                alignment: Alignment.topCenter,
                child: ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 640),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        'Where you want to work',
                        style: Theme.of(context).textTheme.headlineSmall,
                      ),
                      const SizedBox(height: 8),
                      const Text(
                        'Job scoring uses your commute, remote work and relocation preferences.',
                      ),
                      if (!widget.writable) ...[
                        const SizedBox(height: 16),
                        const _ReadOnlyNotice(),
                      ],
                      const SizedBox(height: 24),
                      Text(
                        'Ways you can work',
                        style: Theme.of(context).textTheme.titleMedium,
                      ),
                      const SizedBox(height: 4),
                      for (final entry in _workModes.entries)
                        CheckboxListTile(
                          key: ValueKey('workplace-mode-${entry.key}'),
                          contentPadding: EdgeInsets.zero,
                          controlAffinity: ListTileControlAffinity.leading,
                          title: Text(entry.value),
                          value: _modes.contains(entry.key),
                          onChanged: widget.writable
                              ? (selected) =>
                                    _toggleMode(entry.key, selected ?? false)
                              : null,
                        ),
                      const Text(
                        'If you uncheck an option, your choices for it are kept.',
                      ),
                      if (modesError != null) ...[
                        const SizedBox(height: 8),
                        _InlineError(modesError),
                      ],
                      if (local) ...[
                        const SizedBox(height: 20),
                        DropdownButtonFormField<int>(
                          key: const ValueKey('workplace-radius'),
                          isExpanded: true,
                          initialValue: _draft['radiusKm'] as int,
                          decoration: const InputDecoration(
                            labelText: 'On-site and hybrid: how far from home',
                            helperText:
                                'Distance from the city in profile basics.',
                          ),
                          items: [
                            for (final radius in _radiiKm)
                              DropdownMenuItem(
                                value: radius,
                                child: Text('Within $radius km'),
                              ),
                          ],
                          onChanged: widget.writable
                              ? (radius) {
                                  if (radius != null) {
                                    _update({'radiusKm': radius});
                                  }
                                }
                              : null,
                        ),
                        const SizedBox(height: 16),
                        TextFormField(
                          key: const ValueKey('workplace-other-places'),
                          controller: _otherPlacesController,
                          readOnly: !widget.writable,
                          minLines: 2,
                          maxLines: 5,
                          keyboardType: TextInputType.multiline,
                          decoration: const InputDecoration(
                            labelText: 'Other cities or countries',
                            hintText:
                                'Optional. One a line, such as Berlin or the Netherlands.',
                          ),
                          onChanged: (_) => _onPlacesChanged(),
                          validator: (value) =>
                              _places('otherPlaces', value ?? '').error,
                        ),
                      ],
                      if (_modes.contains('REMOTE')) ...[
                        const SizedBox(height: 24),
                        DropdownButtonFormField<String>(
                          key: const ValueKey('workplace-remote-open-to'),
                          isExpanded: true,
                          initialValue: _draft['remoteOpenTo'] as String,
                          decoration: const InputDecoration(
                            labelText: 'Remote employers',
                          ),
                          items: [
                            for (final entry in _remoteOpenTo.entries)
                              DropdownMenuItem(
                                value: entry.key,
                                child: Text(entry.value),
                              ),
                          ],
                          onChanged: widget.writable
                              ? (value) {
                                  if (value != null) {
                                    _update({'remoteOpenTo': value});
                                  }
                                }
                              : null,
                        ),
                        if (_draft['remoteOpenTo'] == 'countries') ...[
                          const SizedBox(height: 12),
                          Text(
                            'Selected countries',
                            style: Theme.of(context).textTheme.titleSmall,
                          ),
                          const SizedBox(height: 8),
                          if (_remoteCountries.isNotEmpty)
                            Wrap(
                              spacing: 8,
                              runSpacing: 4,
                              children: [
                                for (
                                  var index = 0;
                                  index < _remoteCountries.length;
                                  index++
                                )
                                  InputChip(
                                    key: ValueKey(
                                      'workplace-country-$index-'
                                      '${_remoteCountries[index]}',
                                    ),
                                    label: Text(
                                      workplaceCountryName(
                                        _remoteCountries[index],
                                      ),
                                    ),
                                    onDeleted: widget.writable
                                        ? () {
                                            final countries = _remoteCountries;
                                            countries.removeAt(index);
                                            _update({
                                              'remoteCountries': countries,
                                            });
                                          }
                                        : null,
                                  ),
                              ],
                            )
                          else
                            const Text('No countries selected yet.'),
                          if (widget.writable &&
                              _remoteCountries.length < 60) ...[
                            const SizedBox(height: 8),
                            DropdownButtonFormField<String>(
                              key: ValueKey(
                                'workplace-add-country-'
                                '${_remoteCountries.length}',
                              ),
                              isExpanded: true,
                              initialValue: '',
                              decoration: const InputDecoration(
                                labelText: 'Add a country',
                              ),
                              items: [
                                const DropdownMenuItem(
                                  value: '',
                                  child: Text('Choose…'),
                                ),
                                for (final entry
                                    in workplaceCountryNames.entries)
                                  if (!_remoteCountries.contains(entry.key))
                                    DropdownMenuItem(
                                      value: entry.key,
                                      child: Text(entry.value),
                                    ),
                              ],
                              onChanged: (code) {
                                if (code == null ||
                                    code.isEmpty ||
                                    _remoteCountries.contains(code) ||
                                    _remoteCountries.length >= 60) {
                                  return;
                                }
                                _update({
                                  'remoteCountries': [
                                    ..._remoteCountries,
                                    code,
                                  ],
                                });
                              },
                            ),
                          ] else if (_remoteCountries.length >= 60) ...[
                            const SizedBox(height: 8),
                            const Text('You can select up to 60 countries.'),
                          ],
                        ],
                      ],
                      const SizedBox(height: 24),
                      DropdownButtonFormField<bool>(
                        key: const ValueKey('workplace-relocate'),
                        isExpanded: true,
                        initialValue: _draft['relocate'] as bool,
                        decoration: const InputDecoration(
                          labelText: 'Willing to move',
                        ),
                        items: const [
                          DropdownMenuItem(value: false, child: Text('No')),
                          DropdownMenuItem(value: true, child: Text('Yes, to')),
                        ],
                        onChanged: widget.writable
                            ? (value) {
                                if (value != null) {
                                  _update({'relocate': value});
                                }
                              }
                            : null,
                      ),
                      if (relocate) ...[
                        const SizedBox(height: 16),
                        TextFormField(
                          key: const ValueKey('workplace-relocate-places'),
                          controller: _relocatePlacesController,
                          readOnly: !widget.writable,
                          minLines: 2,
                          maxLines: 5,
                          keyboardType: TextInputType.multiline,
                          decoration: const InputDecoration(
                            labelText: 'Where to',
                            hintText: 'One a line: countries or cities.',
                          ),
                          onChanged: (_) => _onPlacesChanged(),
                          validator: (value) =>
                              _places('relocatePlaces', value ?? '').error,
                        ),
                      ],
                      if (_submitError != null) ...[
                        const SizedBox(height: 16),
                        _InlineError(_submitError!),
                      ],
                    ],
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _ReadOnlyNotice extends StatelessWidget {
  const _ReadOnlyNotice();

  @override
  Widget build(BuildContext context) => Semantics(
    container: true,
    label: 'Read only. Workplace preferences cannot be changed.',
    child: DecoratedBox(
      decoration: BoxDecoration(
        color: Theme.of(context).colorScheme.surfaceContainerHighest,
        borderRadius: BorderRadius.circular(10),
      ),
      child: const Padding(
        padding: EdgeInsets.all(12),
        child: Row(
          children: [
            Icon(Icons.lock_outline, size: 20),
            SizedBox(width: 10),
            Expanded(
              child: Text(
                'Read-only access. You can view this workplace, but changes '
                'are not available.',
              ),
            ),
          ],
        ),
      ),
    ),
  );
}

class _InlineError extends StatelessWidget {
  const _InlineError(this.message);

  final String message;

  @override
  Widget build(BuildContext context) => Semantics(
    liveRegion: true,
    child: Text(
      message,
      style: TextStyle(color: Theme.of(context).colorScheme.error),
    ),
  );
}

class _PlacesResult {
  const _PlacesResult(this.places, this.error);

  final List<String> places;
  final String? error;
}

_PlacesResult _parsePlaces(String raw) {
  final places = <String>[];
  final seen = <String>{};
  for (final part in raw.split(RegExp(r'[\n;]'))) {
    final place = part.trim();
    if (place.isEmpty) continue;
    if (place.length > 100) {
      return const _PlacesResult(
        [],
        'Each place must be 100 characters or fewer.',
      );
    }
    if (seen.add(place)) places.add(place);
  }
  if (places.length > 20) {
    return const _PlacesResult([], 'Enter no more than 20 different places.');
  }
  return _PlacesResult(places, null);
}

Json _copyWorkplace(Json source) => {
  'modes': List<String>.from(source['modes'] as List),
  'radiusKm': source['radiusKm'],
  'otherPlaces': List<String>.from(source['otherPlaces'] as List),
  'remoteOpenTo': source['remoteOpenTo'],
  'remoteCountries': List<String>.from(source['remoteCountries'] as List),
  'relocate': source['relocate'],
  'relocatePlaces': List<String>.from(source['relocatePlaces'] as List),
};
