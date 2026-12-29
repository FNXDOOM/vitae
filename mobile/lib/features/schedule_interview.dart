import 'package:flutter/material.dart';
import '../data/live_api.dart';

class ScheduleInterviewButton extends StatefulWidget {
  const ScheduleInterviewButton({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.application,
    required this.revision,
    required this.current,
    required this.refresh,
    this.previous,
    this.localOnly = false,
  });

  final LiveApi api;
  final Device device;
  final String profile, application, revision;
  final bool Function() current;
  final VoidCallback refresh;
  final DateTime? previous;
  final bool localOnly;

  @override
  State<ScheduleInterviewButton> createState() =>
      _ScheduleInterviewButtonState();
}

class _ScheduleInterviewButtonState extends State<ScheduleInterviewButton> {
  bool busy = false;
  bool submitted = false;

  Future<String?> saveLocal(ScheduleInterviewButton scope, DateTime? at) async {
    final key = draftKey();
    final date = at ?? scope.previous!.toLocal();
    final day = MaterialLocalizations.of(context).formatFullDate(date);
    final time = TimeOfDay.fromDateTime(date).format(context);
    var uncertain = false;
    while (true) {
      if (!mounted || !scope.current()) return null;
      final approved = await showDialog<bool>(
        context: context,
        barrierDismissible: false,
        builder: (ctx) => AlertDialog(
          scrollable: true,
          title: Text(
            uncertain
                ? 'Change unconfirmed'
                : at == null
                ? 'Clear interview date?'
                : 'Save interview date?',
          ),
          content: Text(
            '$day\n$time ${date.timeZoneName}\n\n${uncertain ? 'Retry this exact change or refresh to check the saved date.' : 'Only Vitae will change. Google Calendar and your round notes stay as they are.'}',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: Text(uncertain ? 'Refresh' : 'Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: Text(
                uncertain
                    ? 'Retry change'
                    : at == null
                    ? 'Clear date'
                    : 'Save date',
              ),
            ),
          ],
        ),
      );
      if (!mounted || !scope.current() || approved != true) return null;
      submitted = true;
      try {
        await scope.api.setInterviewDate(
          scope.device,
          scope.profile,
          scope.application,
          scope.revision,
          key,
          scope.previous,
          at,
        );
        return at == null ? 'Interview date cleared.' : 'Interview date saved.';
      } on LiveError catch (e) {
        if (const {400, 401, 403, 404, 409, 413, 422}.contains(e.status)) {
          if (uncertain) {
            return 'Check the saved date in Vitae before making another change.';
          }
          return e.status == 409
              ? 'The interview changed or is linked to a calendar. Check the saved date before continuing.'
              : e.message;
        }
        uncertain = true;
      } catch (_) {
        uncertain = true;
      }
    }
  }

  Future<void> schedule({bool remove = false}) async {
    final scope = widget;
    final previous = scope.previous?.toLocal();
    final moving = previous != null && !remove;
    bool current() => mounted && scope.current();
    if (!current() || busy || submitted) return;
    setState(() => busy = true);
    String? message;
    try {
      final now = DateTime.now();
      DateTime start;
      if (remove) {
        if (previous == null) return;
        start = previous;
      } else {
        final day = await showDatePicker(
          context: context,
          firstDate: scope.localOnly ? DateTime(1) : now,
          initialDate:
              previous != null &&
                  (scope.localOnly || previous.isAfter(now)) &&
                  previous.year >= 1 &&
                  previous.year <= (scope.localOnly ? 9999 : now.year + 5)
              ? previous
              : DateTime(now.year, now.month, now.day + 1),
          lastDate: DateTime(scope.localOnly ? 9999 : now.year + 5, 12, 31),
        );
        if (!mounted || !current() || day == null) return;
        final time = await showTimePicker(
          context: context,
          initialTime: previous == null
              ? const TimeOfDay(hour: 10, minute: 0)
              : TimeOfDay.fromDateTime(previous),
        );
        if (!mounted || !current() || time == null) return;
        start = DateTime(day.year, day.month, day.day, time.hour, time.minute);
        if ((!scope.localOnly && !start.isAfter(DateTime.now())) ||
            start.toUtc().year < 1 ||
            start.toUtc().year > 9999 ||
            start.hour != time.hour ||
            start.minute != time.minute ||
            start.day != day.day) {
          message = scope.localOnly
              ? 'Choose a valid time in your local time zone.'
              : 'Choose a valid future time in your local time zone.';
          return;
        }
        if (start == previous) {
          message = 'Choose a different date or time to reschedule.';
          return;
        }
      }
      if (scope.localOnly) {
        message = await saveLocal(scope, remove ? null : start);
        return;
      }
      final review = await scope.api.scheduleInterview(
        scope.device,
        scope.profile,
        scope.application,
        scope.revision,
        start,
        previous: previous,
        remove: remove,
      );
      if (!mounted || !current() || review == null) return;
      final date = MaterialLocalizations.of(context).formatFullDate(start);
      final label = TimeOfDay.fromDateTime(start).format(context);
      final oldTime = previous == null
          ? ''
          : '${MaterialLocalizations.of(context).formatFullDate(previous)}\n${TimeOfDay.fromDateTime(previous).format(context)} ${previous.timeZoneName}';
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          scrollable: true,
          title: Text(
            remove
                ? 'Remove interview from Google Calendar?'
                : moving
                ? 'Reschedule interview?'
                : 'Add interview to Google Calendar?',
          ),
          content: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(review.summary, style: Theme.of(ctx).textTheme.titleMedium),
              if (moving) ...[
                const SizedBox(height: 12),
                Text('From: $oldTime'),
              ],
              const SizedBox(height: 12),
              Text(
                '${moving ? 'To: ' : ''}$date\n$label ${start.timeZoneName} · ${review.minutes} minutes',
              ),
              const SizedBox(height: 12),
              Text('Account: ${review.account}\nCalendar: ${review.calendar}'),
              const SizedBox(height: 12),
              Text(
                remove
                    ? 'This deletes the linked event and clears the interview date in Vitae. Your round notes stay saved.'
                    : moving
                    ? 'This moves the linked Google Calendar event and updates Vitae. No invitations will be sent.'
                    : 'This saves the interview in Vitae and creates one event. No invitations will be sent.',
              ),
            ],
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              style: remove
                  ? FilledButton.styleFrom(
                      backgroundColor: Theme.of(ctx).colorScheme.error,
                      foregroundColor: Theme.of(ctx).colorScheme.onError,
                    )
                  : null,
              child: Text(
                remove
                    ? 'Delete event'
                    : moving
                    ? 'Move interview'
                    : 'Add interview',
              ),
            ),
          ],
        ),
      );
      if (confirmed != true || !current()) return;
      submitted = true;
      await scope.api.scheduleInterview(
        scope.device,
        scope.profile,
        scope.application,
        scope.revision,
        start,
        approved: review,
        previous: previous,
        remove: remove,
      );
      message = remove
          ? 'Interview removed from Vitae and Google Calendar.'
          : moving
          ? 'Interview rescheduled in Vitae and Google Calendar.'
          : 'Interview added to Vitae and Google Calendar.';
    } catch (error) {
      if (scope.localOnly) {
        message = 'Check the saved interview date in Vitae before continuing.';
      } else if (error is LiveError && error.status == 403) {
        message =
            'Check your Google connection and Calendar permissions in Vitae settings.';
      } else if (error is LiveError && error.status == 409) {
        message =
            'This interview changed or needs review on the web. Refresh the application before continuing.';
      } else {
        message = submitted
            ? 'Scheduling unconfirmed. Check Vitae and Google Calendar before trying again.'
            : 'Could not load the interview details. Refresh and try again.';
      }
    } finally {
      if (mounted) setState(() => busy = false);
      if (mounted && current() && message != null) {
        final result = message;
        await showDialog<void>(
          context: context,
          builder: (ctx) => AlertDialog(
            content: Text(result),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(ctx),
                child: Text(scope.localOnly ? 'Done' : 'Close'),
              ),
            ],
          ),
        );
      }
      if (submitted && current()) {
        if (scope.localOnly) setState(() => submitted = false);
        scope.refresh();
      }
    }
  }

  @override
  Widget build(BuildContext context) => Wrap(
    children: [
      TextButton.icon(
        onPressed: busy || submitted ? null : () => schedule(),
        icon: const Icon(Icons.event_available_outlined),
        label: Text(
          widget.localOnly
              ? widget.previous == null
                    ? 'Set interview date'
                    : 'Change interview date'
              : busy
              ? 'Checking calendar…'
              : widget.previous == null
              ? 'Schedule interview'
              : 'Reschedule interview',
        ),
      ),
      if (widget.previous != null)
        TextButton.icon(
          onPressed: busy || submitted ? null : () => schedule(remove: true),
          icon: const Icon(Icons.event_busy_outlined),
          label: Text(
            widget.localOnly ? 'Clear interview date' : 'Remove interview',
          ),
        ),
    ],
  );
}
