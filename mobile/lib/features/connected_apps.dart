import 'package:flutter/material.dart';

import '../data/live_api.dart';

class ConnectedApps extends StatefulWidget {
  const ConnectedApps({super.key, required this.api, required this.device});
  final LiveApi api;
  final Device device;

  @override
  State<ConnectedApps> createState() => _ConnectedAppsState();
}

class _ConnectedAppsState extends State<ConnectedApps> {
  List<Json>? _items;
  bool _busy = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    _refresh();
  }

  Future<void> _refresh({String? revoke}) async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      if (revoke != null) await widget.api.disconnectApp(widget.device, revoke);
      _items = await widget.api.connectedApps(widget.device);
    } on LiveError catch (error) {
      _error = error.message;
    } catch (_) {
      _error = 'Could not confirm the current connections. Refresh to check.';
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _confirm(Json item) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Revoke access?'),
        content: Text(
          '${item['name']} will lose access immediately. Your applications will stay in Vitae.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Revoke access'),
          ),
        ],
      ),
    );
    if (mounted && confirmed == true) {
      await _refresh(revoke: item['id'] as String);
    }
  }

  String _details(Json item) {
    String date(String value) => MaterialLocalizations.of(
      context,
    ).formatMediumDate(DateTime.parse(value).toLocal());
    return [
      item['readOnly'] == true ? 'Read only' : 'Read and write',
      if (item['expired'] == true)
        'Inactive'
      else if (item['expiresAt'] != null)
        'Expires ${date(item['expiresAt'])}'
      else
        'No expiry',
      if (item['lastUsedAt'] != null) 'Last used ${date(item['lastUsedAt'])}',
    ].join(' · ');
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Connected apps'),
    scrollable: true,
    content: SizedBox(
      width: 480,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text('Paired devices and personal tokens'),
          if (_busy) const LinearProgressIndicator(),
          if (_error != null) Text(_error!),
          if (_items?.isEmpty == true)
            const Text('No devices or tokens are connected.'),
          for (final item in _items ?? const <Json>[])
            ListTile(
              contentPadding: EdgeInsets.zero,
              title: Text(item['name'] as String),
              subtitle: Text(_details(item)),
              trailing: TextButton(
                onPressed: _busy ? null : () => _confirm(item),
                child: const Text('Revoke'),
              ),
            ),
        ],
      ),
    ),
    actions: [
      TextButton(
        onPressed: _busy ? null : () => _refresh(),
        child: const Text('Refresh'),
      ),
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Close'),
      ),
    ],
  );
}
