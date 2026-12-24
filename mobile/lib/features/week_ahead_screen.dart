import 'package:flutter/material.dart';

import '../data/demo_data.dart';
import '../data/live_dashboard.dart';
import '../design/tokens.dart';
import '../design/widgets.dart';
import 'application_sheets.dart';

class WeekAheadScreen extends StatefulWidget {
  const WeekAheadScreen({super.key, required DemoRepository this.repository})
    : items = null,
      onOpen = null;
  const WeekAheadScreen.live({
    super.key,
    required List<ApplicationItem> this.items,
    required ValueChanged<ApplicationItem> this.onOpen,
  }) : repository = null;

  final DemoRepository? repository;
  final List<ApplicationItem>? items;
  final ValueChanged<ApplicationItem>? onOpen;

  @override
  State<WeekAheadScreen> createState() => _WeekAheadScreenState();
}

class _WeekAheadScreenState extends State<WeekAheadScreen> {
  late DateTime _selected;
  DateTime get _today => widget.repository?.today ?? dayOnly(DateTime.now());
  List<CalendarEntry> _events(DateTime day) =>
      widget.repository?.eventsForDate(day) ?? liveEvents(widget.items!, day);

  @override
  void initState() {
    super.initState();
    _selected = _today;
  }

  DateTime _weekStart(DateTime date) {
    final day = dayOnly(date);
    return calendarDay(day, 1 - day.weekday);
  }

  String _monthLabel(DateTime date) {
    const months = <String>[
      'January',
      'February',
      'March',
      'April',
      'May',
      'June',
      'July',
      'August',
      'September',
      'October',
      'November',
      'December',
    ];
    return '${months[date.month - 1]} ${date.year}';
  }

  void _openEvent(CalendarEntry event) {
    if (widget.onOpen != null) {
      for (final item in widget.items!) {
        if (item.id == event.applicationId) widget.onOpen!(item);
      }
      return;
    }
    if (event.applicationId.isNotEmpty) {
      showApplicationDetail(context, widget.repository!, event.applicationId);
      return;
    }
    showDossierSheet<void>(
      context,
      Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: <Widget>[
          Text(event.title, style: Theme.of(context).textTheme.headlineMedium),
          const SizedBox(height: 8),
          Text(
            '${event.timeLabel} · ${event.durationMinutes} min',
            style: Theme.of(context).textTheme.bodyMedium,
          ),
          const SizedBox(height: 8),
          Text(event.subtitle, style: Theme.of(context).textTheme.bodySmall),
          const SizedBox(height: 18),
          primaryButton(context, 'Close', () => Navigator.pop(context)),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    final start = _weekStart(_selected);
    final days = List<DateTime>.generate(
      7,
      (index) => calendarDay(start, index),
    );
    final events = _events(_selected);
    final selectedIndex = _selected.weekday - 1;
    final now = DateTime.now();
    final nextInterview =
        (widget.items ?? widget.repository!.applications)
            .where(
              (item) =>
                  item.interviewAt != null &&
                  (widget.items == null ||
                      (item.stage == DossierStage.interview &&
                          !item.interviewAt!.isBefore(now))),
            )
            .toList()
          ..sort((a, b) => a.interviewAt!.compareTo(b.interviewAt!));
    return ListView(
      children: <Widget>[
        Padding(
          padding: const EdgeInsets.fromLTRB(20, 10, 12, 0),
          child: Row(
            children: <Widget>[
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: <Widget>[
                    Text(
                      'Your week / ${_monthLabel(_selected)}',
                      style: Theme.of(context).textTheme.bodySmall,
                    ),
                    const SizedBox(height: 4),
                    Text(
                      'Week ahead',
                      style: Theme.of(context).textTheme.displaySmall,
                    ),
                  ],
                ),
              ),
              TextButton(
                onPressed: () => setState(() => _selected = _today),
                child: const Text('Today'),
              ),
            ],
          ),
        ),
        Padding(
          padding: const EdgeInsets.fromLTRB(12, 10, 12, 0),
          child: Row(
            children: <Widget>[
              IconButton(
                onPressed: () =>
                    setState(() => _selected = calendarDay(_selected, -7)),
                icon: const Icon(Icons.chevron_left),
                tooltip: 'Previous week',
              ),
              Expanded(
                child: Text(
                  formatLongDate(_selected),
                  textAlign: TextAlign.center,
                  style: Theme.of(context).textTheme.titleSmall,
                ),
              ),
              IconButton(
                onPressed: () =>
                    setState(() => _selected = calendarDay(_selected, 7)),
                icon: const Icon(Icons.chevron_right),
                tooltip: 'Next week',
              ),
            ],
          ),
        ),
        Padding(
          padding: const EdgeInsets.fromLTRB(12, 8, 12, 4),
          child: LayoutBuilder(
            builder: (context, constraints) {
              final dayWidth = constraints.maxWidth / 7;
              final textScale = MediaQuery.of(context).textScaler.scale(1);
              final stripHeight = 88 * textScale + 24;
              return SizedBox(
                height: stripHeight,
                child: Stack(
                  children: <Widget>[
                    Positioned(
                      left: 0,
                      top: 4,
                      bottom: 4,
                      width: dayWidth,
                      child: AnimatedSlide(
                        offset: Offset(selectedIndex.toDouble(), 0),
                        duration: dossierDuration(
                          context,
                          const Duration(milliseconds: 210),
                        ),
                        curve: Curves.easeOutCubic,
                        child: Container(
                          margin: const EdgeInsets.symmetric(horizontal: 4),
                          decoration: BoxDecoration(
                            color: palette.primary,
                            borderRadius: BorderRadius.circular(19),
                          ),
                        ),
                      ),
                    ),
                    Row(
                      children: days.asMap().entries.map((entry) {
                        final index = entry.key;
                        final day = entry.value;
                        final selected = dayOnly(day) == dayOnly(_selected);
                        final dayEvents = _events(day);
                        const labels = <String>[
                          'Mo',
                          'Tu',
                          'We',
                          'Th',
                          'Fr',
                          'Sa',
                          'Su',
                        ];
                        return Expanded(
                          child: Semantics(
                            selected: selected,
                            label:
                                '${formatLongDate(day)}, ${dayEvents.length} events',
                            child: Pressable(
                              onTap: () => setState(() => _selected = day),
                              semanticLabel: 'Show ${formatLongDate(day)}',
                              color: Colors.transparent,
                              borderRadius: 19,
                              minHeight: stripHeight - 16,
                              padding: const EdgeInsets.symmetric(
                                vertical: 4,
                                horizontal: 2,
                              ),
                              child: Column(
                                mainAxisAlignment: MainAxisAlignment.center,
                                children: <Widget>[
                                  Text(
                                    labels[index],
                                    style: Theme.of(context)
                                        .textTheme
                                        .labelSmall
                                        ?.copyWith(
                                          color: selected
                                              ? palette.onPrimary
                                              : palette.muted,
                                        ),
                                  ),
                                  const SizedBox(height: 4),
                                  Text(
                                    day.day.toString(),
                                    style: TextStyle(
                                      fontFamily: DossierScope.of(
                                        context,
                                      ).settings.headingFont,
                                      fontSize: 20,
                                      color: selected
                                          ? palette.onPrimary
                                          : palette.ink,
                                    ),
                                  ),
                                  const SizedBox(height: 5),
                                  Container(
                                    width: 5,
                                    height: 5,
                                    decoration: BoxDecoration(
                                      color: dayEvents.isEmpty
                                          ? Colors.transparent
                                          : (selected
                                                ? palette.onPrimary
                                                : palette.stageColor(
                                                    dayEvents.first.stage,
                                                  )),
                                      shape: BoxShape.circle,
                                    ),
                                  ),
                                ],
                              ),
                            ),
                          ),
                        );
                      }).toList(),
                    ),
                  ],
                ),
              );
            },
          ),
        ),
        const SizedBox(height: 8),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 20),
          child: Row(
            children: <Widget>[
              Expanded(
                child: Text(
                  '${events.length} planned',
                  style: Theme.of(context).textTheme.titleSmall,
                ),
              ),
              if (nextInterview.isNotEmpty)
                TextButton.icon(
                  onPressed: widget.items != null
                      ? () => setState(
                          () => _selected = dayOnly(
                            nextInterview.first.interviewAt!,
                          ),
                        )
                      : () => showInterviewEditor(
                          context,
                          widget.repository!,
                          nextInterview.first.id,
                        ),
                  icon: const Icon(Icons.edit_calendar_outlined, size: 17),
                  label: Text(
                    widget.items == null ? 'Edit next' : 'Next interview',
                  ),
                ),
            ],
          ),
        ),
        const SizedBox(height: 6),
        AnimatedSwitcher(
          duration: dossierDuration(context, const Duration(milliseconds: 240)),
          child: Padding(
            key: ValueKey<DateTime>(dayOnly(_selected)),
            padding: const EdgeInsets.fromLTRB(20, 4, 20, 28),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: <Widget>[
                if (events.isEmpty)
                  const SizedBox(
                    height: 280,
                    child: EmptyState(
                      title: 'Nothing scheduled',
                      message:
                          'Enjoy the open space, or edit an interview to add it here.',
                      icon: Icons.event_available_outlined,
                    ),
                  )
                else
                  ...events.asMap().entries.map((entry) {
                    final event = entry.value;
                    final color = palette.stageColor(event.stage);
                    return Entrance(
                      index: entry.key,
                      child: Padding(
                        padding: const EdgeInsets.only(bottom: 12),
                        child: Row(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: <Widget>[
                            SizedBox(
                              width: 62,
                              child: Padding(
                                padding: const EdgeInsets.only(top: 15),
                                child: Text(
                                  event.timeLabel,
                                  style: Theme.of(context).textTheme.bodySmall,
                                ),
                              ),
                            ),
                            Expanded(
                              child: PaperCard(
                                onTap: () => _openEvent(event),
                                semanticLabel: 'Open ${event.title}',
                                borderColor: color.withValues(alpha: 0.35),
                                color: palette.stageTint(event.stage),
                                padding: const EdgeInsets.all(14),
                                child: Row(
                                  children: <Widget>[
                                    Container(
                                      width: 4,
                                      height: 42,
                                      decoration: BoxDecoration(
                                        color: color,
                                        borderRadius: BorderRadius.circular(4),
                                      ),
                                    ),
                                    const SizedBox(width: 12),
                                    Expanded(
                                      child: Column(
                                        crossAxisAlignment:
                                            CrossAxisAlignment.start,
                                        children: <Widget>[
                                          Text(
                                            event.title,
                                            style: Theme.of(
                                              context,
                                            ).textTheme.titleSmall,
                                          ),
                                          const SizedBox(height: 4),
                                          Text(
                                            event.subtitle,
                                            style: Theme.of(
                                              context,
                                            ).textTheme.bodySmall,
                                          ),
                                          if (event.place.isNotEmpty)
                                            Text(
                                              event.place,
                                              style: Theme.of(context)
                                                  .textTheme
                                                  .bodySmall
                                                  ?.copyWith(
                                                    color: palette.muted,
                                                  ),
                                            ),
                                        ],
                                      ),
                                    ),
                                    Icon(
                                      Icons.chevron_right,
                                      color: palette.muted,
                                    ),
                                  ],
                                ),
                              ),
                            ),
                          ],
                        ),
                      ),
                    );
                  }),
              ],
            ),
          ),
        ),
      ],
    );
  }
}
