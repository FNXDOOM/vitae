import 'package:flutter/material.dart';
import '../data/live_api.dart';

class SearchNotStarted implements Exception {
  const SearchNotStarted();
}

class PortalSearch extends StatefulWidget {
  const PortalSearch({super.key, required this.request, this.previous});
  final String? previous;
  final Future<({String status, int found})> Function(String, Json?) request;
  @override
  State<PortalSearch> createState() => _PortalSearchState();
}

class _PortalSearchState extends State<PortalSearch> {
  String key = draftKey();
  String keywords = '', country = '', place = '';
  bool remote = false, busy = false, started = false, finished = false;
  String? message;
  bool get valid =>
      keywords.isNotEmpty && RegExp(r'^[a-z]{2}$').hasMatch(country);
  Future<void> submit({bool previous = false}) async {
    if (busy || finished) return;
    if (previous && !started && widget.previous != null) {
      key = widget.previous!;
      started = true;
    }
    if (!started && !valid) return;
    final query = started
        ? null
        : {
            'keywords': keywords,
            'place': place,
            'country': country,
            'remoteOnly': remote,
          };
    setState(() {
      busy = true;
      started = true;
    });
    try {
      final result = await widget.request(key, query);
      if (!mounted) return;
      setState(() {
        finished = ['DONE', 'FAILED'].contains(result.status);
        message = switch (result.status) {
          'DONE' =>
            'Search complete. ${result.found} new positions. Check the web search history for individual portal results.',
          'FAILED' =>
            'Search stopped. Check portal settings and search history in Vitae.',
          _ =>
            'Searching your enabled portals. Results appear in the shared library.',
        };
      });
    } on SearchNotStarted {
      if (!mounted) return;
      setState(() {
        finished = true;
        message = 'No request was sent. Check secure storage and reopen Find.';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        finished =
            e is LiveError && [400, 401, 403, 404, 409].contains(e.status);
        message = finished
            ? 'Search unavailable. Check your portal settings, country and permissions.'
            : 'Search unconfirmed. Check status before starting another search.';
      });
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  @override
  Widget build(BuildContext context) => PopScope(
    canPop: !busy,
    child: AlertDialog(
      scrollable: true,
      title: const Text('Search portals'),
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (!started) ...[
            TextField(
              maxLength: 200,
              decoration: const InputDecoration(labelText: 'Keywords'),
              onChanged: (v) => setState(() => keywords = v.trim()),
            ),
            TextField(
              maxLength: 2,
              decoration: const InputDecoration(
                labelText: 'Country code',
                hintText: 'DE, GB, US',
              ),
              onChanged: (v) =>
                  setState(() => country = v.trim().toLowerCase()),
            ),
            TextField(
              maxLength: 200,
              decoration: const InputDecoration(
                labelText: 'City or region (optional)',
              ),
              onChanged: (v) => place = v.trim(),
            ),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('Remote only'),
              value: remote,
              onChanged: (v) => setState(() => remote = v),
            ),
            const Text(
              'This sends the search to your enabled job portals and may use their quota. Results are shared across profiles.',
            ),
          ] else
            Text(
              key == widget.previous
                  ? 'Last search on this device'
                  : '$keywords · ${country.toUpperCase()}',
            ),
          if (busy) const LinearProgressIndicator(),
          if (message != null) Text(message!),
        ],
      ),
      actions: [
        TextButton(
          onPressed: busy ? null : () => Navigator.pop(context, started),
          child: Text(started ? 'View positions' : 'Cancel'),
        ),
        if (!started && widget.previous != null)
          TextButton(
            onPressed: busy ? null : () => submit(previous: true),
            child: const Text('Check last search'),
          ),
        if (!finished)
          FilledButton(
            onPressed: busy || (!started && !valid) ? null : () => submit(),
            child: Text(started ? 'Check status' : 'Start search'),
          ),
      ],
    ),
  );
}
