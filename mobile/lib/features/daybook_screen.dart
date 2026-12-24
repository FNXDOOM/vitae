import 'package:flutter/material.dart';

import '../data/demo_data.dart';
import '../data/live_dashboard.dart';
import '../design/tokens.dart';
import '../design/widgets.dart';
import 'application_sheets.dart';

class DaybookScreen extends StatelessWidget {
  const DaybookScreen({
    super.key,
    required DemoRepository this.repository,
    required this.onNewApplication,
    required this.onOpenTrack,
    required this.onOpenFind,
    required this.onOpenDocs,
    required this.onOpenCalendar,
  }) : live = null;

  const DaybookScreen.live({
    super.key,
    required LiveDaybookData this.live,
    required this.onNewApplication,
    required this.onOpenTrack,
    required this.onOpenDocs,
    required this.onOpenCalendar,
  }) : repository = null,
       onOpenFind = null;

  final DemoRepository? repository;
  final LiveDaybookData? live;
  final VoidCallback? onNewApplication;
  final VoidCallback onOpenTrack;
  final VoidCallback? onOpenFind;
  final VoidCallback onOpenDocs;
  final VoidCallback onOpenCalendar;

  String _greeting() {
    final hour = DateTime.now().hour;
    final name = live == null ? ', Jane' : '';
    if (hour < 12) return 'Good morning$name';
    if (hour < 18) return 'Good afternoon$name';
    return 'Good evening$name';
  }

  String _reason(ApplicationItem application) {
    switch (application.stage) {
      case DossierStage.offer:
        return 'Review your offer';
      case DossierStage.draft:
        return application.notes.isEmpty
            ? 'Finish your application'
            : application.notes;
      case DossierStage.interview:
        return 'Prepare for your interview';
      case DossierStage.screening:
        return 'Your screening is in progress';
      case DossierStage.sent:
        return 'Follow up if you have not heard back';
      case DossierStage.accepted:
        return 'Confirm the next steps';
      case DossierStage.rejected:
      case DossierStage.declined:
        return 'Closed';
    }
  }

  DateTime? _due(ApplicationItem application) {
    return application.deadline ?? application.interviewAt;
  }

  @override
  Widget build(BuildContext context) {
    final scope = DossierScope.of(context);
    final palette = scope.palette;
    final applications = live?.items ?? repository!.applications;
    final now = DateTime.now();
    void open(ApplicationItem item) {
      if (live != null) {
        live!.open(item);
      } else {
        showApplicationDetail(context, repository!, item.id);
      }
    }

    final interviews =
        applications
            .where(
              (item) =>
                  item.stage == DossierStage.interview &&
                  item.interviewAt != null &&
                  (live == null || !item.interviewAt!.isBefore(now)),
            )
            .toList()
          ..sort((a, b) => a.interviewAt!.compareTo(b.interviewAt!));
    final nextInterview = interviews.isEmpty ? null : interviews.first;
    final byId = {for (final item in applications) item.id: item};
    final priorities = {
      for (final priority in live?.dashboard.priorities ?? const <Priority>[])
        if ((priority.id != nextInterview?.id || priority.due == null) &&
            byId.containsKey(priority.id) &&
            (priority.due == null ||
                priority.due!.isBefore(calendarDay(now, 8))))
          priority.id: priority,
    };
    final needsYou = live != null
        ? [for (final id in priorities.keys) byId[id]!]
        : applications
              .where(
                (item) =>
                    !item.stage.isClosed && item.stage != DossierStage.sent,
              )
              .take(4)
              .toList();
    final counts = live?.dashboard.periods[live!.period];
    final sent =
        counts?.sent ??
        applications.where((item) => item.stage != DossierStage.draft).length;
    final heardBack =
        counts?.heardBack ??
        applications
            .where(
              (item) =>
                  item.stage == DossierStage.screening ||
                  item.stage == DossierStage.interview ||
                  item.stage == DossierStage.offer ||
                  item.stage == DossierStage.accepted,
            )
            .length;
    final interviewCount =
        counts?.interviews ??
        applications
            .where(
              (item) =>
                  item.stage == DossierStage.interview ||
                  item.stage == DossierStage.offer ||
                  item.stage == DossierStage.accepted,
            )
            .length;
    final offers =
        counts?.offers ??
        applications
            .where(
              (item) =>
                  item.stage == DossierStage.offer ||
                  item.stage == DossierStage.accepted,
            )
            .length;

    return ListView(
      padding: const EdgeInsets.fromLTRB(20, 10, 20, 30),
      children: <Widget>[
        Entrance(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: <Widget>[
              Text(
                formatLongDate(repository?.today ?? now),
                style: Theme.of(context).textTheme.bodySmall,
              ),
              const SizedBox(height: 7),
              Text(
                _greeting(),
                style: Theme.of(context).textTheme.displayMedium,
              ),
              const SizedBox(height: 8),
              Text(
                '$sent sent · $heardBack heard back · ${needsYou.length == 1 ? '1 thing needs you' : '${needsYou.length} things need you'}',
                style: Theme.of(
                  context,
                ).textTheme.bodyMedium?.copyWith(color: palette.muted),
              ),
            ],
          ),
        ),
        if (scope.settings.showDailyNote) ...<Widget>[
          const SizedBox(height: 14),
          Entrance(
            index: 1,
            child: SizedBox(
              height: 158,
              child: Stack(
                children: <Widget>[
                  const Positioned(
                    left: 2,
                    top: 4,
                    child: HandwrittenNote(
                      'Keep going, one kind step at a time.',
                    ),
                  ),
                  Positioned(
                    right: 0,
                    bottom: 0,
                    width: 260,
                    child: InkArtwork(
                      height: 132,
                      semanticLabel:
                          'A lighthouse drawn in ink beside the water',
                    ),
                  ),
                ],
              ),
            ),
          ),
        ],
        const SizedBox(height: 10),
        if (nextInterview != null)
          Entrance(
            index: 2,
            child: PaperCard(
              onTap: () => open(nextInterview),
              semanticLabel: 'Open next interview at ${nextInterview.company}',
              raised: true,
              borderColor: palette
                  .stageColor(DossierStage.interview)
                  .withValues(alpha: 0.35),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: <Widget>[
                  Row(
                    children: <Widget>[
                      Expanded(
                        child: StageBadge(DossierStage.interview, filled: true),
                      ),
                      Text(
                        formatClock(nextInterview.interviewAt!),
                        style: Theme.of(context).textTheme.labelLarge,
                      ),
                      const SizedBox(width: 8),
                      Icon(Icons.arrow_outward, size: 18, color: palette.muted),
                    ],
                  ),
                  const SizedBox(height: 14),
                  Text(
                    nextInterview.company,
                    style: Theme.of(context).textTheme.headlineMedium,
                  ),
                  const SizedBox(height: 4),
                  Text(
                    nextInterview.role,
                    style: Theme.of(
                      context,
                    ).textTheme.bodyMedium?.copyWith(color: palette.muted),
                  ),
                  const SizedBox(height: 12),
                  Text(
                    live == null
                        ? 'Tap for the brief, documents and preparation notes.'
                        : formatLongDate(nextInterview.interviewAt!),
                    style: Theme.of(context).textTheme.bodySmall,
                  ),
                ],
              ),
            ),
          )
        else
          Entrance(
            index: 2,
            child: PaperCard(
              child: Row(
                children: <Widget>[
                  Icon(Icons.event_available_outlined, color: palette.success),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Text(
                      needsYou.isEmpty
                          ? 'No upcoming interviews.'
                          : 'No interview scheduled. Your next priority is below.',
                      style: Theme.of(context).textTheme.bodyMedium,
                    ),
                  ),
                ],
              ),
            ),
          ),
        const SizedBox(height: 24),
        Entrance(
          index: 3,
          child: SectionHeading(
            'Needs you',
            subtitle: needsYou.length > 12
                ? 'First 12 priorities'
                : 'Due first, on top',
            action: TextButton(
              onPressed: onOpenTrack,
              child: const Text('View board'),
            ),
          ),
        ),
        const SizedBox(height: 8),
        if (needsYou.isEmpty)
          PaperCard(
            child: Text(
              'All caught up. Nice.',
              style: Theme.of(
                context,
              ).textTheme.bodyMedium?.copyWith(color: palette.muted),
            ),
          )
        else
          ...needsYou.take(12).toList().asMap().entries.map((entry) {
            final application = entry.value;
            final due = live == null
                ? _due(application)
                : priorities[application.id]?.due;
            return Entrance(
              index: 4 + entry.key,
              child: Column(
                children: <Widget>[
                  Pressable(
                    onTap: () => open(application),
                    semanticLabel: 'Open ${application.company}',
                    padding: const EdgeInsets.symmetric(
                      vertical: 13,
                      horizontal: 4,
                    ),
                    child: Row(
                      children: <Widget>[
                        StageBadge(application.stage, showLabel: false),
                        const SizedBox(width: 12),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: <Widget>[
                              Text(
                                application.company,
                                style: Theme.of(context).textTheme.titleSmall,
                                overflow: TextOverflow.ellipsis,
                              ),
                              const SizedBox(height: 3),
                              Text(
                                '${application.role} · ${priorities[application.id]?.reason ?? _reason(application)}',
                                style: Theme.of(context).textTheme.bodySmall,
                                maxLines: 2,
                                overflow: TextOverflow.ellipsis,
                              ),
                              if (due != null)
                                Text(
                                  formatShortDate(due),
                                  style: Theme.of(context).textTheme.bodySmall
                                      ?.copyWith(color: palette.warning),
                                ),
                            ],
                          ),
                        ),
                        Icon(Icons.chevron_right, color: palette.muted),
                      ],
                    ),
                  ),
                  Divider(color: palette.line),
                ],
              ),
            );
          }),
        const SizedBox(height: 20),
        Entrance(
          index: 8,
          child: PaperCard(
            onTap: live == null ? onOpenDocs : null,
            semanticLabel: 'Open your search summary',
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: <Widget>[
                Row(
                  children: <Widget>[
                    Expanded(
                      child: Text(
                        'Your search so far',
                        style: Theme.of(context).textTheme.headlineSmall,
                      ),
                    ),
                    if (live != null)
                      DropdownButton<String>(
                        value: live!.period,
                        onChanged: (value) {
                          if (value != null) live!.changePeriod(value);
                        },
                        items: const [
                          DropdownMenuItem(
                            value: 'all',
                            child: Text('All time'),
                          ),
                          DropdownMenuItem(
                            value: '30d',
                            child: Text('30 days'),
                          ),
                          DropdownMenuItem(
                            value: '90d',
                            child: Text('90 days'),
                          ),
                        ],
                      )
                    else
                      Text(
                        'All time',
                        style: Theme.of(context).textTheme.bodySmall,
                      ),
                  ],
                ),
                const SizedBox(height: 18),
                Row(
                  children: <Widget>[
                    Expanded(
                      child: _FunnelStat(value: sent, label: 'sent'),
                    ),
                    Expanded(
                      child: _FunnelStat(value: heardBack, label: 'heard back'),
                    ),
                    Expanded(
                      child: _FunnelStat(
                        value: interviewCount,
                        label: 'interviews',
                      ),
                    ),
                    Expanded(
                      child: _FunnelStat(value: offers, label: 'offers'),
                    ),
                  ],
                ),
                const SizedBox(height: 16),
                ClipRRect(
                  borderRadius: BorderRadius.circular(5),
                  child: LinearProgressIndicator(
                    value: sent == 0 ? 0 : heardBack / sent,
                    minHeight: 7,
                    backgroundColor: palette.track,
                    color: palette.stageColor(DossierStage.screening),
                  ),
                ),
              ],
            ),
          ),
        ),
        const SizedBox(height: 18),
        if (onNewApplication != null)
          Entrance(
            index: 9,
            child: SizedBox(
              width: double.infinity,
              child: primaryButton(
                context,
                'New application',
                onNewApplication!,
                icon: Icons.add,
              ),
            ),
          ),
        const SizedBox(height: 10),
        Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: <Widget>[
            TextButton.icon(
              onPressed: onOpenFind ?? onOpenDocs,
              icon: Icon(
                live == null ? Icons.search : Icons.description_outlined,
                size: 17,
              ),
              label: Text(live == null ? 'Find work' : 'Documents'),
            ),
            TextButton.icon(
              onPressed: onOpenCalendar,
              icon: const Icon(Icons.calendar_today_outlined, size: 17),
              label: const Text('Week ahead'),
            ),
          ],
        ),
      ],
    );
  }
}

class _FunnelStat extends StatelessWidget {
  const _FunnelStat({required this.value, required this.label});

  final int value;
  final String label;

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: <Widget>[
        Text(
          value.toString(),
          style: Theme.of(context).textTheme.headlineMedium,
        ),
        Text(
          label,
          style: Theme.of(
            context,
          ).textTheme.bodySmall?.copyWith(color: palette.muted),
          overflow: TextOverflow.ellipsis,
        ),
      ],
    );
  }
}
