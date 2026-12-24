import 'dart:math' as math;

import 'package:flutter/material.dart';

import 'tokens.dart';

class DossierIcon extends StatelessWidget {
  const DossierIcon(
    this.asset, {
    super.key,
    this.size = 22,
    this.color,
    this.semanticLabel,
    this.fallback = Icons.circle_outlined,
  });

  final String asset;
  final double size;
  final Color? color;
  final String? semanticLabel;
  final IconData fallback;

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    final image = Image.asset(
      'assets/icons/$asset.png',
      width: size,
      height: size,
      fit: BoxFit.contain,
      color: color ?? palette.ink,
      colorBlendMode: BlendMode.srcIn,
      errorBuilder: (context, error, stackTrace) {
        return Icon(fallback, size: size, color: color ?? palette.ink);
      },
    );
    if (semanticLabel == null) return ExcludeSemantics(child: image);
    return Semantics(label: semanticLabel, image: true, child: image);
  }
}

class DossierMark extends StatelessWidget {
  const DossierMark({super.key, this.size = 36});

  final double size;

  @override
  Widget build(BuildContext context) {
    final scope = DossierScope.of(context);
    return Semantics(
      label: 'Vitae',
      child: Container(
        width: size,
        height: size,
        decoration: BoxDecoration(
          color: scope.palette.primary,
          borderRadius: BorderRadius.circular(size * 0.23),
        ),
        alignment: Alignment.center,
        child: ExcludeSemantics(
          child: Image.asset(
            'assets/images/vitae-mark.png',
            width: size,
            height: size,
            fit: BoxFit.cover,
            errorBuilder: (context, error, stackTrace) => Text(
              'D',
              style: TextStyle(
                fontFamily: scope.settings.headingFont,
                color: scope.palette.onPrimary,
                fontSize: size * 0.58,
                fontWeight: FontWeight.w600,
                height: 1,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class StageBadge extends StatelessWidget {
  const StageBadge(
    this.stage, {
    super.key,
    this.filled = false,
    this.showLabel = true,
  });

  final DossierStage stage;
  final bool filled;
  final bool showLabel;

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    final color = palette.stageColor(stage);
    final row = Row(
      mainAxisSize: MainAxisSize.min,
      children: <Widget>[
        Container(
          width: 8,
          height: 8,
          decoration: BoxDecoration(color: color, shape: BoxShape.circle),
        ),
        if (showLabel) ...<Widget>[
          const SizedBox(width: 7),
          Flexible(
            child: Text(
              stage.label,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                fontFamily: DossierScope.of(context).settings.bodyFont,
                fontSize: 12,
                fontWeight: FontWeight.w600,
                color: filled ? palette.ink : palette.muted,
              ),
            ),
          ),
        ],
      ],
    );
    return Semantics(
      label: 'Stage: ${stage.label}',
      child: filled
          ? Container(
              padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 6),
              decoration: BoxDecoration(
                color: palette.stageTint(stage),
                borderRadius: BorderRadius.circular(20),
              ),
              child: row,
            )
          : row,
    );
  }
}

class Pressable extends StatefulWidget {
  const Pressable({
    super.key,
    required this.child,
    this.onTap,
    this.semanticLabel,
    this.color = Colors.transparent,
    this.border,
    this.borderRadius = 12,
    this.padding = const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
    this.minHeight = 48,
  });

  final Widget child;
  final VoidCallback? onTap;
  final String? semanticLabel;
  final Color color;
  final Border? border;
  final double borderRadius;
  final EdgeInsetsGeometry padding;
  final double minHeight;

  @override
  State<Pressable> createState() => _PressableState();
}

class _PressableState extends State<Pressable> {
  bool _pressed = false;

  @override
  Widget build(BuildContext context) {
    final radius = BorderRadius.circular(widget.borderRadius);
    return Semantics(
      button: true,
      enabled: widget.onTap != null,
      label: widget.semanticLabel,
      child: Material(
        color: widget.color,
        borderRadius: radius,
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: widget.onTap,
          onHighlightChanged: (value) {
            if (mounted) setState(() => _pressed = value);
          },
          borderRadius: radius,
          child: AnimatedScale(
            scale: _pressed ? 0.985 : 1,
            duration: dossierDuration(
              context,
              const Duration(milliseconds: 120),
            ),
            curve: Curves.easeOut,
            child: Container(
              constraints: BoxConstraints(minHeight: widget.minHeight),
              padding: widget.padding,
              decoration: BoxDecoration(
                border: widget.border,
                borderRadius: radius,
              ),
              alignment: Alignment.center,
              child: widget.child,
            ),
          ),
        ),
      ),
    );
  }
}

class PaperCard extends StatelessWidget {
  const PaperCard({
    super.key,
    required this.child,
    this.onTap,
    this.semanticLabel,
    this.padding = const EdgeInsets.all(16),
    this.color,
    this.borderColor,
    this.radius = 12,
    this.raised = false,
  });

  final Widget child;
  final VoidCallback? onTap;
  final String? semanticLabel;
  final EdgeInsetsGeometry padding;
  final Color? color;
  final Color? borderColor;
  final double radius;
  final bool raised;

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    final fill = color ?? palette.card;
    final border = Border.all(color: borderColor ?? palette.lineCard);
    if (onTap != null) {
      return Pressable(
        onTap: onTap,
        semanticLabel: semanticLabel,
        color: fill,
        border: border,
        borderRadius: radius,
        padding: padding,
        child: child,
      );
    }
    return Container(
      padding: padding,
      decoration: BoxDecoration(
        color: fill,
        border: border,
        borderRadius: BorderRadius.circular(radius),
        boxShadow: raised
            ? <BoxShadow>[
                BoxShadow(
                  color: Colors.black.withValues(
                    alpha: palette.isDark ? 0.22 : 0.06,
                  ),
                  blurRadius: 18,
                  offset: const Offset(0, 7),
                ),
              ]
            : null,
      ),
      child: child,
    );
  }
}

class SectionHeading extends StatelessWidget {
  const SectionHeading(this.title, {super.key, this.action, this.subtitle});

  final String title;
  final Widget? action;
  final String? subtitle;

  @override
  Widget build(BuildContext context) {
    return Row(
      crossAxisAlignment: CrossAxisAlignment.center,
      children: <Widget>[
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: <Widget>[
              Text(title, style: Theme.of(context).textTheme.headlineSmall),
              if (subtitle != null)
                Padding(
                  padding: const EdgeInsets.only(top: 3),
                  child: Text(
                    subtitle!,
                    style: Theme.of(context).textTheme.bodySmall,
                  ),
                ),
            ],
          ),
        ),
        ?action,
      ],
    );
  }
}

class Entrance extends StatefulWidget {
  const Entrance({
    super.key,
    required this.child,
    this.index = 0,
    this.distance = 14,
  });

  final Widget child;
  final int index;
  final double distance;

  @override
  State<Entrance> createState() => _EntranceState();
}

class _EntranceState extends State<Entrance>
    with SingleTickerProviderStateMixin {
  late final AnimationController _controller;
  bool _started = false;

  @override
  void initState() {
    super.initState();
    _controller = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 420),
    );
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (dossierReduceMotion(context)) {
      _controller.value = 1;
    } else if (!_started) {
      _started = true;
      _controller.forward();
    }
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final begin = math.min(0.4, widget.index * 0.06);
    final curve = Interval(begin, begin + 0.6, curve: Curves.easeOutCubic);
    return AnimatedBuilder(
      animation: _controller,
      child: RepaintBoundary(child: widget.child),
      builder: (context, child) {
        final value = curve.transform(_controller.value);
        return Transform.translate(
          offset: Offset(0, (1 - value) * widget.distance),
          child: child,
        );
      },
    );
  }
}

enum InkArtKind { landscape, plane, letter }

class InkArtwork extends StatefulWidget {
  const InkArtwork({
    super.key,
    this.kind = InkArtKind.landscape,
    this.animate = true,
    this.height = 140,
    this.semanticLabel,
  });

  final InkArtKind kind;
  final bool animate;
  final double height;
  final String? semanticLabel;

  @override
  State<InkArtwork> createState() => _InkArtworkState();
}

class _InkArtworkState extends State<InkArtwork>
    with SingleTickerProviderStateMixin {
  late final AnimationController _controller;
  bool _started = false;

  @override
  void initState() {
    super.initState();
    _controller = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 1250),
    );
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (!widget.animate || dossierReduceMotion(context)) {
      _controller.value = 1;
    } else if (!_started) {
      _started = true;
      _controller.forward();
    }
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    return Semantics(
      label: widget.semanticLabel,
      excludeSemantics: widget.semanticLabel == null,
      child: RepaintBoundary(
        child: CustomPaint(
          painter: _InkPainter(
            animation: _controller,
            color: palette.ink,
            note: palette.note,
            accent: palette.stageColor(DossierStage.offer),
            kind: widget.kind,
          ),
          child: SizedBox(width: double.infinity, height: widget.height),
        ),
      ),
    );
  }
}

class _InkPainter extends CustomPainter {
  const _InkPainter({
    required this.animation,
    required this.color,
    required this.note,
    required this.accent,
    required this.kind,
  }) : super(repaint: animation);

  final Animation<double> animation;
  double get progress => animation.value;
  final Color color;
  final Color note;
  final Color accent;
  final InkArtKind kind;

  Paint get _stroke => Paint()
    ..color = color.withValues(alpha: 0.72)
    ..style = PaintingStyle.stroke
    ..strokeWidth = 1.25
    ..strokeCap = StrokeCap.round
    ..strokeJoin = StrokeJoin.round;

  void _drawPartial(Canvas canvas, Path path, double value) {
    final clamped = value.clamp(0.0, 1.0);
    for (final metric in path.computeMetrics()) {
      final extracted = metric.extractPath(0, metric.length * clamped);
      canvas.drawPath(extracted, _stroke);
    }
  }

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 300, size.height / 100);
    if (kind == InkArtKind.landscape) _paintLandscape(canvas);
    if (kind == InkArtKind.plane) _paintPlane(canvas);
    if (kind == InkArtKind.letter) _paintLetter(canvas);
    canvas.restore();
  }

  void _paintLandscape(Canvas canvas) {
    final sunPaint = Paint()..color = accent.withValues(alpha: 0.32 * progress);
    canvas.drawCircle(Offset(222, 30 + (1 - progress) * 18), 17, sunPaint);
    final hills = Path()
      ..moveTo(0, 70)
      ..quadraticBezierTo(38, 54, 78, 66)
      ..quadraticBezierTo(122, 82, 164, 59)
      ..quadraticBezierTo(212, 39, 300, 65);
    _drawPartial(canvas, hills, progress * 1.2);
    final water = Path()
      ..moveTo(0, 82)
      ..quadraticBezierTo(70, 76, 136, 83)
      ..quadraticBezierTo(218, 91, 300, 80);
    _drawPartial(canvas, water, progress * 1.35 - 0.15);
    for (var i = 0; i < 4; i += 1) {
      final line = Path()
        ..moveTo(18 + i * 19, 89 + i % 2 * 4)
        ..lineTo(74 + i * 29, 89 + i % 2 * 4);
      _drawPartial(canvas, line, progress * 1.5 - 0.25 - i * 0.05);
    }
    final lighthouse = Path()
      ..moveTo(190, 66)
      ..lineTo(197, 28)
      ..lineTo(207, 28)
      ..lineTo(214, 66)
      ..moveTo(194, 28)
      ..lineTo(194, 20)
      ..lineTo(210, 20)
      ..lineTo(210, 28)
      ..moveTo(190, 20)
      ..lineTo(202, 10)
      ..lineTo(214, 20)
      ..moveTo(197, 40)
      ..lineTo(207, 40)
      ..moveTo(185, 66)
      ..lineTo(219, 66);
    _drawPartial(canvas, lighthouse, progress * 1.4 - 0.2);
    final rays = Path()
      ..moveTo(214, 17)
      ..lineTo(246, 10)
      ..moveTo(214, 22)
      ..lineTo(250, 22)
      ..moveTo(190, 17)
      ..lineTo(164, 11);
    _drawPartial(canvas, rays, progress * 1.6 - 0.45);
  }

  void _paintPlane(Canvas canvas) {
    final trail = Path()
      ..moveTo(12, 78)
      ..cubicTo(62, 72, 72, 18, 118, 40)
      ..cubicTo(154, 58, 186, 74, 270, 22);
    _drawPartial(canvas, trail, progress * 1.25);
    final plane = Path()
      ..moveTo(122, 39)
      ..lineTo(270, 12)
      ..lineTo(196, 82)
      ..lineTo(174, 55)
      ..lineTo(144, 68)
      ..lineTo(153, 47)
      ..close();
    _drawPartial(canvas, plane, progress * 1.5 - 0.2);
    final fold = Path()
      ..moveTo(153, 47)
      ..lineTo(270, 12)
      ..moveTo(174, 55)
      ..lineTo(196, 82)
      ..moveTo(122, 39)
      ..lineTo(174, 55);
    _drawPartial(canvas, fold, progress * 1.7 - 0.4);
    canvas.drawCircle(
      Offset(224, 54),
      31,
      Paint()..color = accent.withValues(alpha: 0.08 * progress),
    );
  }

  void _paintLetter(Canvas canvas) {
    final envelope = Path()
      ..addRRect(RRect.fromRectXY(const Rect.fromLTWH(48, 20, 204, 66), 5, 5))
      ..moveTo(48, 24)
      ..lineTo(150, 66)
      ..lineTo(252, 24)
      ..moveTo(48, 82)
      ..lineTo(122, 51)
      ..moveTo(252, 82)
      ..lineTo(178, 51);
    _drawPartial(canvas, envelope, progress * 1.25);
    final stamp = Path()..addOval(const Rect.fromLTWH(206, 30, 30, 30));
    _drawPartial(canvas, stamp, progress * 1.6 - 0.35);
    final lines = Path()
      ..moveTo(70, 96)
      ..lineTo(176, 96)
      ..moveTo(70, 101)
      ..lineTo(142, 101);
    _drawPartial(canvas, lines, progress * 1.7 - 0.45);
  }

  @override
  bool shouldRepaint(_InkPainter oldDelegate) {
    return oldDelegate.animation != animation ||
        oldDelegate.note != note ||
        oldDelegate.color != color ||
        oldDelegate.accent != accent ||
        oldDelegate.kind != kind;
  }
}

// A closed dropdown lays out every item. Load only the selected typeface
// until the full menu of font previews is actually opened.
List<Widget> selectedFontLabels(List<FontOption> fonts, String selected) => [
  for (final font in fonts)
    if (font.family == selected)
      Align(
        alignment: Alignment.centerLeft,
        child: Text(
          font.label,
          overflow: TextOverflow.ellipsis,
          style: TextStyle(fontFamily: selected),
        ),
      )
    else
      const SizedBox.shrink(),
];

class HandwrittenNote extends StatelessWidget {
  const HandwrittenNote(this.text, {super.key});

  final String text;

  @override
  Widget build(BuildContext context) {
    final scope = DossierScope.of(context);
    return Text(
      text,
      style: TextStyle(
        fontFamily: scope.settings.noteFont,
        fontSize: 23,
        fontWeight: FontWeight.w500,
        color: scope.palette.note,
        height: 1.1,
      ),
    );
  }
}

class EmptyState extends StatelessWidget {
  const EmptyState({
    super.key,
    required this.title,
    required this.message,
    this.icon = Icons.inbox_outlined,
    this.action,
  });

  final String title;
  final String message;
  final IconData icon;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    return Center(
      child: Padding(
        padding: const EdgeInsets.all(32),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: <Widget>[
            Container(
              width: 64,
              height: 64,
              decoration: BoxDecoration(
                color: palette.track,
                shape: BoxShape.circle,
              ),
              child: Icon(icon, size: 28, color: palette.muted),
            ),
            const SizedBox(height: 18),
            Text(
              title,
              style: Theme.of(context).textTheme.headlineSmall,
              textAlign: TextAlign.center,
            ),
            const SizedBox(height: 8),
            Text(
              message,
              style: Theme.of(
                context,
              ).textTheme.bodyMedium?.copyWith(color: palette.muted),
              textAlign: TextAlign.center,
            ),
            if (action != null) ...<Widget>[
              const SizedBox(height: 18),
              action!,
            ],
          ],
        ),
      ),
    );
  }
}

class DemoBanner extends StatelessWidget {
  const DemoBanner({super.key, this.compact = false});

  final bool compact;

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    return Container(
      padding: EdgeInsets.symmetric(horizontal: compact ? 8 : 10, vertical: 6),
      decoration: BoxDecoration(
        color: palette.warningSurface,
        borderRadius: BorderRadius.circular(20),
        border: Border.all(color: palette.warning.withValues(alpha: 0.25)),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: <Widget>[
          Icon(Icons.science_outlined, size: 13, color: palette.warning),
          const SizedBox(width: 5),
          Text(
            compact ? 'DEMO' : 'DEMO DATA',
            style: TextStyle(
              fontFamily: DossierScope.of(context).settings.bodyFont,
              fontSize: 10,
              fontWeight: FontWeight.w700,
              letterSpacing: 0.08,
              color: palette.warning,
            ),
          ),
        ],
      ),
    );
  }
}

class DossierSheet extends StatelessWidget {
  const DossierSheet({super.key, required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    final maxHeight = MediaQuery.sizeOf(context).height * 0.92;
    return SafeArea(
      top: false,
      child: Padding(
        padding: EdgeInsets.only(
          bottom: MediaQuery.viewInsetsOf(context).bottom,
        ),
        child: Container(
          constraints: BoxConstraints(maxHeight: maxHeight),
          decoration: BoxDecoration(
            color: palette.card,
            borderRadius: const BorderRadius.vertical(top: Radius.circular(24)),
            border: Border.all(color: palette.lineCard),
          ),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: <Widget>[
              const SizedBox(height: 9),
              Container(
                width: 42,
                height: 4,
                decoration: BoxDecoration(
                  color: palette.faint,
                  borderRadius: BorderRadius.circular(4),
                ),
              ),
              Flexible(
                child: SingleChildScrollView(
                  padding: const EdgeInsets.fromLTRB(20, 14, 20, 24),
                  child: child,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

Future<T?> showDossierSheet<T>(BuildContext context, Widget child) {
  return showModalBottomSheet<T>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    builder: (context) => DossierSheet(child: child),
  );
}

Widget primaryButton(
  BuildContext context,
  String label,
  VoidCallback? onTap, {
  IconData? icon,
}) {
  final palette = DossierScope.of(context).palette;
  return Pressable(
    onTap: onTap,
    semanticLabel: label,
    color: palette.primary,
    borderRadius: 9,
    child: Row(
      mainAxisAlignment: MainAxisAlignment.center,
      mainAxisSize: MainAxisSize.max,
      children: <Widget>[
        if (icon != null) ...<Widget>[
          Icon(icon, size: 18, color: palette.onPrimary),
          const SizedBox(width: 8),
        ],
        Flexible(
          child: Text(
            label,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            textAlign: TextAlign.center,
            style: TextStyle(
              fontFamily: DossierScope.of(context).settings.bodyFont,
              fontSize: 14,
              fontWeight: FontWeight.w600,
              color: palette.onPrimary,
            ),
          ),
        ),
      ],
    ),
  );
}

Widget secondaryButton(
  BuildContext context,
  String label,
  VoidCallback? onTap, {
  IconData? icon,
}) {
  final palette = DossierScope.of(context).palette;
  return Pressable(
    onTap: onTap,
    semanticLabel: label,
    color: palette.card,
    border: Border.all(color: palette.lineControl),
    borderRadius: 9,
    child: Row(
      mainAxisAlignment: MainAxisAlignment.center,
      mainAxisSize: MainAxisSize.max,
      children: <Widget>[
        if (icon != null) ...<Widget>[
          Icon(icon, size: 18, color: palette.ink),
          const SizedBox(width: 8),
        ],
        Flexible(
          child: Text(
            label,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            textAlign: TextAlign.center,
            style: TextStyle(
              fontFamily: DossierScope.of(context).settings.bodyFont,
              fontSize: 14,
              fontWeight: FontWeight.w600,
              color: palette.ink,
            ),
          ),
        ),
      ],
    ),
  );
}
