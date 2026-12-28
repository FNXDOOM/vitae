import 'package:flutter/material.dart';
import '../data/live_api.dart';
import '../data/search_receipt_store.dart';

class SearchNotStarted implements Exception {
  const SearchNotStarted();
}

class SearchReceiptNotUpdated implements Exception {
  const SearchReceiptNotUpdated();
}

class PortalSearch extends StatefulWidget {
  const PortalSearch({
    super.key,
    required this.request,
    this.previous,
    this.pending,
    this.pages = false,
  });
  final String? previous;
  final Json? pending;
  final bool pages;
  final Future<PortalResult> Function(String, Json?) request;
  @override
  State<PortalSearch> createState() => _PortalSearchState();
}

class _PortalSearchState extends State<PortalSearch> {
  String key = draftKey();
  String keywords = '', country = '', place = '';
  bool remote = false, busy = false, started = false, finished = false;
  bool more = false, retry = false, continuation = false;
  Json? pending;
  String? message;
  bool get valid =>
      keywords.isNotEmpty &&
      SearchReceiptStore.validText(keywords) &&
      SearchReceiptStore.validText(place) &&
      RegExp(r'^[a-z]{2}$').hasMatch(country);
  Future<void> submit({
    bool previous = false,
    bool next = false,
    bool resend = false,
  }) async {
    if (busy || finished && !next || next && !more || resend && !retry) return;
    if (previous && !started && widget.previous != null) {
      key = widget.previous!;
      started = true;
      pending = widget.pending;
      continuation = pending?.containsKey('previousRequestKey') == true;
    }
    if (!started && !valid) return;
    Json? query;
    if (next) {
      query = {'previousRequestKey': key};
      key = draftKey();
      continuation = true;
    } else if (resend) {
      query = pending!;
    } else if (!started) {
      query = {
        'keywords': keywords,
        'place': place,
        'country': country,
        'remoteOnly': remote,
      };
    }
    if (widget.pages && query != null) pending = query;
    setState(() {
      busy = true;
      started = true;
      finished = false;
      more = false;
      retry = false;
      message = null;
    });
    try {
      final result = await widget.request(key, query);
      if (!mounted) return;
      setState(() {
        pending = null;
        more = widget.pages && result.more;
        finished = ['DONE', 'FAILED'].contains(result.status);
        message = switch (result.status) {
          'DONE' when continuation =>
            '${result.found} positions in this search.',
          'DONE' => 'Search complete. ${result.found} new positions.',
          'FAILED' =>
            'Search stopped. Check portal settings and search history in Vitae.',
          _ =>
            'Searching your enabled portals. Results appear in the shared library.',
        };
      });
    } on SearchReceiptNotUpdated {
      if (!mounted) return;
      setState(() {
        finished = true;
        message =
            'Could not update secure storage. Reopen Find and check the last search before sending anything else.';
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
        retry =
            widget.pages &&
            pending != null &&
            query == null &&
            e is LiveError &&
            e.status == 404;
        if (retry) {
          message =
              'No receipt found. Retry only the saved request. It may use portal quota.';
          return;
        }
        if (pending != null &&
            !widget.pages &&
            e is LiveError &&
            e.status == 404) {
          finished = true;
          message =
              'The saved request is still on this device. Re-enable portal pages to retry it.';
          return;
        }
        finished =
            e is LiveError && [400, 401, 403, 404, 409, 422].contains(e.status);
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
          if (!started && widget.pending != null)
            const Text(
              'A search is unconfirmed. Check its status before making another request.',
            )
          else if (!started) ...[
            TextField(
              maxLength: 200,
              decoration: InputDecoration(
                labelText: 'Keywords',
                errorText: SearchReceiptStore.validText(keywords)
                    ? null
                    : 'Use one line of up to 200 characters.',
              ),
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
              decoration: InputDecoration(
                labelText: 'City or region (optional)',
                errorText: SearchReceiptStore.validText(place)
                    ? null
                    : 'Use one line of up to 200 characters.',
              ),
              onChanged: (v) => setState(() => place = v.trim()),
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
              key == widget.previous || keywords.isEmpty
                  ? 'Last search on this device'
                  : '$keywords · ${country.toUpperCase()}',
            ),
          if (busy) const LinearProgressIndicator(),
          if (message != null) Text(message!),
          if (more)
            const Text(
              'Loading another page uses portal quota and adds results to the shared library.',
            ),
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
        if (more)
          FilledButton(
            onPressed: busy ? null : () => submit(next: true),
            child: const Text('Load next page'),
          )
        else if (retry)
          FilledButton(
            onPressed: busy ? null : () => submit(resend: true),
            child: const Text('Retry same request'),
          )
        else if (!finished && (started || widget.pending == null))
          FilledButton(
            onPressed: busy || (!started && !valid) ? null : () => submit(),
            child: Text(started ? 'Check status' : 'Start search'),
          ),
      ],
    ),
  );
}
