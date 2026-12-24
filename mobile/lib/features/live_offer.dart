import 'package:flutter/material.dart';
import '../data/live_api.dart';

const _labels = {
  'salary': 'Offered salary',
  'holidays': 'Holidays',
  'office': 'Office',
  'decideBy': 'Decide by',
  'startDate': 'Start date',
};

class OfferSummary extends StatelessWidget {
  const OfferSummary({super.key, required this.offer, required this.onEdit});
  final LiveOffer offer;
  final VoidCallback? onEdit;

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      Text('Offer', style: Theme.of(context).textTheme.titleLarge),
      if (offer.postedSalary.isNotEmpty)
        SelectableText('Posted salary: ${offer.postedSalary}'),
      for (final field in _labels.entries)
        if (offer.terms[field.key]!.isNotEmpty)
          SelectableText('${field.value}: ${offer.terms[field.key]}'),
      if (offer.terms.values.every((v) => v.isEmpty))
        const Text('No offer details saved yet.'),
      if (onEdit != null)
        TextButton(
          onPressed: onEdit,
          child: Text(offer.id == null ? 'Add offer details' : 'Edit offer'),
        ),
      const Divider(height: 28),
    ],
  );
}

class OfferEditor extends StatefulWidget {
  const OfferEditor({
    super.key,
    required this.data,
    required this.save,
    required this.close,
  });
  final ActivityData data;
  final Future<void> Function(Map<String, String>, String) save;
  final ValueChanged<bool> close;
  @override
  State<OfferEditor> createState() => _OfferEditorState();
}

class _OfferEditorState extends State<OfferEditor> {
  late final terms = Map<String, String>.of(widget.data.offer!.terms);
  String? requestKey, error;
  bool busy = false, rejected = false;

  Future<void> pick(String field) async {
    final value = terms[field]!;
    final date = await showDatePicker(
      context: context,
      initialDate: value.isEmpty ? DateTime.now() : DateTime.parse(value),
      firstDate: DateTime(1),
      lastDate: DateTime(9999, 12, 31),
    );
    if (mounted && date != null && requestKey == null) {
      setState(() => terms[field] = date.toIso8601String().substring(0, 10));
    }
  }

  Future<void> save() async {
    if (busy || rejected) return;
    setState(() {
      busy = true;
      error = null;
      requestKey ??= draftKey();
    });
    try {
      await widget.save(Map.unmodifiable(terms), requestKey!);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        rejected =
            e is LiveError && [400, 401, 403, 404, 409].contains(e.status);
        error = rejected
            ? 'Offer rejected. Copy your changes before reloading.'
            : 'Save unconfirmed. Retry the same offer or reload to check.';
      });
      return;
    }
    if (mounted) widget.close(true);
  }

  @override
  Widget build(BuildContext context) {
    final locked = requestKey != null;
    final changed = terms.entries.any(
      (e) => widget.data.offer!.terms[e.key] != e.value,
    );
    return Scaffold(
      appBar: AppBar(
        automaticallyImplyLeading: false,
        title: const Text('Offer details'),
      ),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.all(20),
          children: [
            const Text(
              'Saving details leaves the application stage unchanged. No reply will be sent.',
            ),
            const SizedBox(height: 16),
            for (final field in ['salary', 'holidays', 'office'])
              TextFormField(
                key: ValueKey(field),
                initialValue: terms[field],
                readOnly: locked,
                maxLength: field == 'office' ? 300 : 200,
                decoration: InputDecoration(labelText: _labels[field]),
                onChanged: (v) => setState(() => terms[field] = v.trim()),
              ),
            for (final field in ['decideBy', 'startDate'])
              ListTile(
                contentPadding: EdgeInsets.zero,
                title: Text(_labels[field]!),
                subtitle: Text(
                  terms[field]!.isEmpty ? 'Choose a date' : terms[field]!,
                ),
                onTap: locked ? null : () => pick(field),
                trailing: terms[field]!.isEmpty
                    ? const Icon(Icons.calendar_today_outlined)
                    : IconButton(
                        tooltip: 'Clear ${_labels[field]!.toLowerCase()}',
                        icon: const Icon(Icons.clear),
                        onPressed: locked
                            ? null
                            : () => setState(() => terms[field] = ''),
                      ),
              ),
            if (error != null)
              Text(
                error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            if (busy) const LinearProgressIndicator(),
            FilledButton(
              onPressed: busy || rejected || !changed ? null : save,
              child: Text(locked && !rejected ? 'Retry save' : 'Save offer'),
            ),
            TextButton(
              onPressed: busy ? null : () => widget.close(locked),
              child: Text(locked ? 'Discard and reload' : 'Cancel'),
            ),
          ],
        ),
      ),
    );
  }
}
