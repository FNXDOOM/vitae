import 'package:flutter/material.dart';

import '../data/live_api.dart';

const _statuses = {
  'PENDING': 'Pending',
  'SENDING': 'Sending',
  'SENT': 'Sent',
  'FAILED': 'Failed',
  'UNKNOWN': 'Unconfirmed — check the receiver before resending',
};

class _Delivery {
  _Delivery(this.channel, this.event, this.status, this.attempts, this.at);

  final String channel, event, status;
  final int attempts;
  final DateTime at;

  static List<_Delivery> parse(Json data) {
    final items = data['items'];
    if (data.length != 1 || items is! List || items.length > 50) {
      throw const FormatException();
    }
    return items.map((item) {
      if (item is! Json || item.length != 5) throw const FormatException();
      final channel = item['channel'];
      final event = item['event'];
      final status = _statuses[item['status']];
      final count = item['attempts'];
      final time = item['at'];
      if (channel is! String ||
          channel.trim().isEmpty ||
          channel.length > 60 ||
          event is! String ||
          event.trim().isEmpty ||
          event.length > 200 ||
          status == null ||
          count is! int ||
          count < 0 ||
          time is! String ||
          !time.endsWith('Z')) {
        throw const FormatException();
      }
      return _Delivery(
        channel,
        event,
        status,
        count,
        DateTime.parse(time).toLocal(),
      );
    }).toList();
  }
}

class NotificationLogScreen extends StatefulWidget {
  const NotificationLogScreen({
    super.key,
    required this.api,
    required this.device,
  });

  final LiveApi api;
  final Device device;

  @override
  State<NotificationLogScreen> createState() => _NotificationLogScreenState();
}

class _NotificationLogScreenState extends State<NotificationLogScreen> {
  List<_Delivery>? _items;
  String? _error;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    if (!widget.device.browser) {
      _error = 'Open the delivery log in the signed-in web app.';
      return;
    }
    setState(() {
      _items = null;
      _error = null;
    });
    try {
      final rows = _Delivery.parse(
        await widget.api.notificationLog(widget.device),
      );
      if (mounted) setState(() => _items = rows);
    } catch (e) {
      if (mounted) {
        setState(
          () => _error = e is LiveError
              ? e.message
              : 'Could not read the delivery log.',
        );
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final items = _items;
    final problem = _error;
    final format = MaterialLocalizations.of(context);
    return Scaffold(
      appBar: AppBar(
        title: const Text('Delivery log'),
        actions: [
          IconButton(
            tooltip: 'Reload delivery log',
            icon: const Icon(Icons.refresh),
            onPressed:
                widget.device.browser && (items != null || problem != null)
                ? _load
                : null,
          ),
        ],
      ),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.all(16),
          children: [
            if (problem != null)
              Semantics(liveRegion: true, child: Text(problem))
            else if (items == null)
              const LinearProgressIndicator()
            else if (items.isEmpty)
              const Text('No notification deliveries recorded.')
            else ...[
              const Text(
                'Latest 50 deliveries, newest first. Times show when each message was sent or last updated, in your local time.',
              ),
              const SizedBox(height: 12),
              for (final row in items) ...[
                ListTile(
                  contentPadding: EdgeInsets.zero,
                  title: Text(row.event),
                  subtitle: Text(
                    '${row.channel} · ${row.status} · ${row.attempts} ${row.attempts == 1 ? 'attempt' : 'attempts'}\n'
                    '${format.formatMediumDate(row.at)} ${row.at.year}, ${format.formatTimeOfDay(TimeOfDay.fromDateTime(row.at), alwaysUse24HourFormat: MediaQuery.alwaysUse24HourFormatOf(context))}',
                  ),
                ),
                const Divider(),
              ],
            ],
          ],
        ),
      ),
    );
  }
}
