import 'package:flutter/material.dart';

import 'data/demo_data.dart';
import 'data/live_api.dart';
import 'design/tokens.dart';
import 'design/widgets.dart';
import 'features/application_sheets.dart';
import 'features/daybook_screen.dart';
import 'features/file_cabinet_screen.dart';
import 'features/live_screen.dart';
import 'features/match_deck_screen.dart';
import 'features/proof_room_screen.dart';
import 'features/reply_desk_screen.dart';
import 'features/settings_screen.dart';
import 'features/week_ahead_screen.dart';

enum DossierDestination { daybook, track, find, docs, calendar, inbox }

extension DossierDestinationPresentation on DossierDestination {
  String get label {
    switch (this) {
      case DossierDestination.daybook:
        return 'Today';
      case DossierDestination.track:
        return 'Track';
      case DossierDestination.find:
        return 'Find';
      case DossierDestination.docs:
        return 'Docs';
      case DossierDestination.calendar:
        return 'Calendar';
      case DossierDestination.inbox:
        return 'Inbox';
    }
  }

  String get iconAsset {
    switch (this) {
      case DossierDestination.daybook:
        return 'home';
      case DossierDestination.track:
        return 'track';
      case DossierDestination.find:
        return 'find';
      case DossierDestination.docs:
        return 'docs';
      case DossierDestination.calendar:
        return 'calendar';
      case DossierDestination.inbox:
        return 'inbox';
    }
  }

  IconData get fallbackIcon {
    switch (this) {
      case DossierDestination.daybook:
        return Icons.home_outlined;
      case DossierDestination.track:
        return Icons.work_outline;
      case DossierDestination.find:
        return Icons.search_outlined;
      case DossierDestination.docs:
        return Icons.description_outlined;
      case DossierDestination.calendar:
        return Icons.calendar_today_outlined;
      case DossierDestination.inbox:
        return Icons.inbox_outlined;
    }
  }
}

class AppShell extends StatefulWidget {
  const AppShell({
    super.key,
    required this.repository,
    this.resumeLive = false,
    this.apiFactory,
  });
  final bool resumeLive;
  final LiveApi Function(String server)? apiFactory;

  final DemoRepository repository;

  @override
  State<AppShell> createState() => _AppShellState();
}

class _AppShellState extends State<AppShell>
    with SingleTickerProviderStateMixin {
  DossierDestination _destination = DossierDestination.daybook;
  final _pages = <DossierDestination, Widget>{};
  late final _transition = AnimationController(
    vsync: this,
    value: 1,
    duration: const Duration(milliseconds: 190),
  );
  double _direction = 1;

  @override
  void initState() {
    super.initState();
    if (widget.resumeLive) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) {
          Navigator.of(context).push(
            MaterialPageRoute<void>(
              builder: (_) => LiveScreen(apiFactory: widget.apiFactory),
            ),
          );
        }
      });
    }
  }

  @override
  void dispose() {
    _transition.dispose();
    super.dispose();
  }

  void _go(DossierDestination destination) {
    if (_destination == destination) return;
    _direction = destination.index > _destination.index ? 1 : -1;
    setState(() => _destination = destination);
    if (dossierReduceMotion(context)) {
      _transition.value = 1;
    } else {
      _transition.forward(from: 0);
    }
  }

  Future<void> _newApplication() async {
    final id = await showNewApplication(context, widget.repository);
    if (!mounted || id == null) return;
    _go(DossierDestination.track);
    ScaffoldMessenger.of(context).showSnackBar(
      const SnackBar(content: Text('Application added to Track · demo data')),
    );
  }

  void _openSettings() {
    Navigator.of(context).push(
      MaterialPageRoute<void>(builder: (context) => const SettingsScreen()),
    );
  }

  Widget _screen() {
    switch (_destination) {
      case DossierDestination.daybook:
        return DaybookScreen(
          repository: widget.repository,
          onNewApplication: _newApplication,
          onOpenTrack: () => _go(DossierDestination.track),
          onOpenFind: () => _go(DossierDestination.find),
          onOpenDocs: () => _go(DossierDestination.docs),
          onOpenCalendar: () => _go(DossierDestination.calendar),
        );
      case DossierDestination.track:
        return FileCabinetScreen(
          repository: widget.repository,
          onNewApplication: _newApplication,
        );
      case DossierDestination.find:
        return MatchDeckScreen(repository: widget.repository);
      case DossierDestination.docs:
        return ProofRoomScreen(repository: widget.repository);
      case DossierDestination.calendar:
        return WeekAheadScreen(repository: widget.repository);
      case DossierDestination.inbox:
        return ReplyDeskScreen(
          repository: widget.repository,
          onOpenSettings: _openSettings,
        );
    }
  }

  Widget _header(BuildContext context, bool compact) {
    final palette = DossierScope.of(context).palette;
    return Container(
      padding: const EdgeInsets.fromLTRB(14, 7, 8, 7),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.line)),
      ),
      child: Row(
        children: <Widget>[
          const DossierMark(size: 33),
          if (!compact) ...<Widget>[
            const SizedBox(width: 10),
            Text(
              'Vitae',
              style: Theme.of(context).textTheme.titleLarge?.copyWith(
                fontFamily: DossierScope.of(context).settings.headingFont,
                letterSpacing: -0.5,
              ),
            ),
            const SizedBox(width: 10),
            const DemoBanner(compact: true),
          ],
          const Spacer(),
          IconButton(
            onPressed: () => _go(DossierDestination.calendar),
            tooltip: 'Week ahead',
            icon: DossierIcon(
              'calendar',
              color: _destination == DossierDestination.calendar
                  ? palette.ink
                  : palette.muted,
              fallback: Icons.calendar_today_outlined,
            ),
          ),
          IconButton(
            onPressed: () => _go(DossierDestination.inbox),
            tooltip: 'Inbox',
            icon: DossierIcon(
              'inbox',
              color: _destination == DossierDestination.inbox
                  ? palette.ink
                  : palette.muted,
              fallback: Icons.inbox_outlined,
            ),
          ),
          SizedBox(
            width: 44,
            height: 44,
            child: Pressable(
              onTap: _openSettings,
              semanticLabel: 'Open Jane Doe profile and settings',
              color: palette.paper,
              border: Border.all(color: palette.lineField),
              borderRadius: 22,
              padding: EdgeInsets.zero,
              minHeight: 44,
              child: Text('JD', style: Theme.of(context).textTheme.labelLarge),
            ),
          ),
        ],
      ),
    );
  }

  Widget _bottomNav(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    return Container(
      decoration: BoxDecoration(
        color: palette.card,
        border: Border(top: BorderSide(color: palette.lineCard)),
      ),
      padding: const EdgeInsets.fromLTRB(7, 6, 7, 7),
      child: Row(
        children: <Widget>[
          Expanded(child: _navItem(context, DossierDestination.daybook)),
          Expanded(child: _navItem(context, DossierDestination.track)),
          SizedBox(
            width: 64,
            child: Center(
              child: Pressable(
                onTap: _newApplication,
                semanticLabel: 'New application',
                color: palette.primary,
                borderRadius: 15,
                minHeight: 48,
                padding: EdgeInsets.zero,
                child: Icon(Icons.add, color: palette.onPrimary, size: 27),
              ),
            ),
          ),
          Expanded(child: _navItem(context, DossierDestination.find)),
          Expanded(child: _navItem(context, DossierDestination.docs)),
        ],
      ),
    );
  }

  Widget _navItem(BuildContext context, DossierDestination destination) {
    final palette = DossierScope.of(context).palette;
    final selected = _destination == destination;
    return Pressable(
      onTap: () => _go(destination),
      semanticLabel: destination.label,
      color: selected ? palette.navActive : Colors.transparent,
      borderRadius: 11,
      minHeight: 57,
      padding: const EdgeInsets.symmetric(vertical: 5, horizontal: 2),
      child: Column(
        mainAxisAlignment: MainAxisAlignment.center,
        children: <Widget>[
          AnimatedContainer(
            duration: dossierDuration(
              context,
              const Duration(milliseconds: 180),
            ),
            width: selected ? 25 : 0,
            height: 2,
            color: selected ? palette.ink : Colors.transparent,
          ),
          const SizedBox(height: 3),
          DossierIcon(
            destination.iconAsset,
            size: 21,
            color: selected ? palette.ink : palette.muted,
            fallback: destination.fallbackIcon,
          ),
          const SizedBox(height: 3),
          Text(
            destination.label,
            style: TextStyle(
              fontFamily: DossierScope.of(context).settings.bodyFont,
              fontSize: 10,
              fontWeight: selected ? FontWeight.w700 : FontWeight.w500,
              color: selected ? palette.ink : palette.muted,
            ),
          ),
        ],
      ),
    );
  }

  Widget _sideRail(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    return Container(
      width: 218,
      color: palette.paper,
      padding: const EdgeInsets.fromLTRB(14, 18, 14, 16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: <Widget>[
          Row(
            children: <Widget>[
              const DossierMark(size: 36),
              const SizedBox(width: 10),
              Expanded(
                child: Text(
                  'Vitae',
                  overflow: TextOverflow.ellipsis,
                  style: Theme.of(context).textTheme.headlineSmall,
                ),
              ),
            ],
          ),
          const SizedBox(height: 14),
          const DemoBanner(),
          const SizedBox(height: 22),
          ...DossierDestination.values.map((destination) {
            final selected = _destination == destination;
            return Padding(
              padding: const EdgeInsets.only(bottom: 5),
              child: Pressable(
                onTap: () => _go(destination),
                semanticLabel: destination.label,
                color: selected ? palette.navActive : Colors.transparent,
                border: selected ? Border.all(color: palette.lineCard) : null,
                borderRadius: 10,
                minHeight: 48,
                padding: const EdgeInsets.symmetric(
                  horizontal: 12,
                  vertical: 10,
                ),
                child: Row(
                  children: <Widget>[
                    DossierIcon(
                      destination.iconAsset,
                      size: 21,
                      color: selected ? palette.ink : palette.muted,
                      fallback: destination.fallbackIcon,
                    ),
                    const SizedBox(width: 12),
                    Text(
                      destination.label,
                      style: Theme.of(context).textTheme.labelLarge?.copyWith(
                        color: selected ? palette.ink : palette.muted,
                      ),
                    ),
                  ],
                ),
              ),
            );
          }),
          const Spacer(),
          secondaryButton(
            context,
            'Profile & settings',
            _openSettings,
            icon: Icons.settings_outlined,
          ),
          const SizedBox(height: 12),
          Text(
            'Demo workspace · local data',
            textAlign: TextAlign.center,
            style: Theme.of(context).textTheme.bodySmall,
          ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    return AnimatedBuilder(
      animation: widget.repository,
      builder: (context, child) {
        return LayoutBuilder(
          builder: (context, constraints) {
            final wide = constraints.maxWidth >= 840;
            final compact = constraints.maxWidth < 430;
            // Keep visited tabs mounted, refreshing their data when selected.
            _pages[_destination] = _screen();
            final panel = Container(
              margin: wide ? const EdgeInsets.all(12) : EdgeInsets.zero,
              decoration: BoxDecoration(
                color: palette.surface,
                borderRadius: wide
                    ? BorderRadius.circular(16)
                    : BorderRadius.zero,
                border: wide ? Border.all(color: palette.lineCard) : null,
              ),
              child: Column(
                children: <Widget>[
                  _header(context, compact),
                  Expanded(
                    child: ClipRect(
                      child: AnimatedBuilder(
                        animation: _transition,
                        child: Stack(
                          fit: StackFit.expand,
                          children: [
                            for (final entry in _pages.entries)
                              Offstage(
                                key: ValueKey(entry.key),
                                offstage: entry.key != _destination,
                                child: TickerMode(
                                  enabled: entry.key == _destination,
                                  child: ExcludeFocus(
                                    excluding: entry.key != _destination,
                                    child: RepaintBoundary(child: entry.value),
                                  ),
                                ),
                              ),
                          ],
                        ),
                        builder: (context, child) {
                          final remaining =
                              1 -
                              Curves.easeOutCubic.transform(_transition.value);
                          return Transform.translate(
                            offset: Offset(14 * _direction * remaining, 0),
                            child: child,
                          );
                        },
                      ),
                    ),
                  ),
                ],
              ),
            );
            return Scaffold(
              backgroundColor: palette.paper,
              bottomNavigationBar: wide
                  ? null
                  : SafeArea(
                      top: false,
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [_bottomNav(context)],
                      ),
                    ),
              body: SafeArea(
                bottom: wide,
                child: Row(
                  children: <Widget>[
                    if (wide) _sideRail(context),
                    Expanded(child: panel),
                  ],
                ),
              ),
            );
          },
        );
      },
    );
  }
}
