import 'dart:convert';
import 'package:flutter/material.dart';
import '../data/live_api.dart';

class DraftHeaderForm extends StatefulWidget {
  const DraftHeaderForm({super.key, required this.preview, this.sent = false});
  final bool sent;
  final HeaderPreview preview;
  @override
  State<DraftHeaderForm> createState() => _DraftHeaderFormState();
}

class _DraftHeaderFormState extends State<DraftHeaderForm> {
  static const fields = {
    'name': ('Name', 200),
    'headline': ('Headline', 300),
    'email': ('Email', 320),
    'phone': ('Phone', 60),
    'city': ('City', 120),
    'country': ('Country', 120),
  };
  final form = GlobalKey<FormState>();
  late final Json draft = jsonDecode(jsonEncode(widget.preview.header)) as Json;
  List get links => draft['links'] as List;
  bool get changed => jsonEncode(draft) != jsonEncode(widget.preview.header);
  bool leaving = false;

  Widget field(Json row, String key, (String, int) spec) => Padding(
    padding: const EdgeInsets.only(bottom: 14),
    child: TextFormField(
      key: ValueKey('header-$key'),
      initialValue: row[key] as String,
      decoration: InputDecoration(labelText: spec.$1),
      onChanged: (v) => setState(() => row[key] = v),
      validator: (v) {
        if ((v ?? '').length > spec.$2) return 'Maximum ${spec.$2} characters';
        if (key == 'url' && (v ?? '').trim().isEmpty) {
          return 'Enter an address or remove this link';
        }
        return null;
      },
    ),
  );

  Future<void> finish({bool refresh = false, bool discard = false}) async {
    if (leaving || (!discard && !refresh && !form.currentState!.validate())) {
      return;
    }
    final shared = widget.preview.shared;
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text(
          discard
              ? 'Discard header edits?'
              : widget.sent
              ? 'Save the header on the sent copy?'
              : refresh
              ? 'Replace this draft’s header?'
              : 'Save this draft’s header?',
        ),
        content: discard
            ? const Text('Your unsaved changes will be lost.')
            : Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  if (refresh && shared != null) ...[
                    const Text(
                      'These profile details replace the current header and any unsaved edits. Empty fields clear the draft values.',
                    ),
                    const SizedBox(height: 12),
                    for (final e in fields.entries)
                      Text(
                        '${e.value.$1}: ${shared[e.key] == '' ? '—' : shared[e.key]}',
                      ),
                    if ((shared['links'] as List).isEmpty)
                      const Text('Links: none'),
                    for (final link in (shared['links'] as List).cast<Json>())
                      Text('${link['label']}: ${link['url']}'),
                    const SizedBox(height: 12),
                  ],
                  Text(
                    widget.sent
                        ? 'This changes the saved copy only. Nothing will be resent.'
                        : 'This application keeps its own profile copy. Later profile changes require a manual refresh. The shared profile stays unchanged.',
                  ),
                ],
              ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Keep editing'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: Text(
              discard
                  ? 'Discard'
                  : refresh
                  ? 'Replace header'
                  : 'Save header',
            ),
          ),
        ],
      ),
    );
    if (!mounted || ok != true) return;
    setState(() => leaving = true);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) {
        Navigator.pop<Json>(
          context,
          discard
              ? null
              : refresh
              ? {'useProfile': true}
              : {'header': draft},
        );
      }
    });
  }

  @override
  Widget build(BuildContext context) => PopScope<Json>(
    canPop: leaving || !changed,
    onPopInvokedWithResult: (didPop, _) {
      if (!didPop) finish(discard: true);
    },
    child: Scaffold(
      appBar: AppBar(
        title: const Text('Résumé header'),
        actions: [
          TextButton(
            onPressed: changed ? () => finish() : null,
            child: const Text('Review'),
          ),
        ],
      ),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(20),
          child: Form(
            key: form,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text('Only for this application'),
                if (widget.preview.shared != null)
                  TextButton(
                    onPressed: () => finish(refresh: true),
                    child: const Text('Use profile header'),
                  ),
                const SizedBox(height: 16),
                for (final e in fields.entries) field(draft, e.key, e.value),
                for (final link in links.cast<Json>())
                  Column(
                    key: ObjectKey(link),
                    children: [
                      field(link, 'label', ('Link label', 40)),
                      field(link, 'url', ('Link address', 500)),
                      TextButton(
                        onPressed: () => setState(() => links.remove(link)),
                        child: const Text('Remove link'),
                      ),
                    ],
                  ),
                if (links.length < 8)
                  TextButton.icon(
                    onPressed: () => setState(
                      () =>
                          links.add(<String, dynamic>{'label': '', 'url': ''}),
                    ),
                    icon: const Icon(Icons.add),
                    label: const Text('Add link'),
                  ),
              ],
            ),
          ),
        ),
      ),
    ),
  );
}
