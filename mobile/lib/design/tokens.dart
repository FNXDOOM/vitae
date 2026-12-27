import 'package:flutter/material.dart';
import 'package:shared_preferences/shared_preferences.dart';

enum DossierStage {
  draft,
  sent,
  screening,
  interview,
  offer,
  accepted,
  rejected,
  declined,
}

extension DossierStagePresentation on DossierStage {
  String get label {
    switch (this) {
      case DossierStage.draft:
        return 'Draft';
      case DossierStage.sent:
        return 'Sent';
      case DossierStage.screening:
        return 'Screening';
      case DossierStage.interview:
        return 'Interview';
      case DossierStage.offer:
        return 'Offer';
      case DossierStage.accepted:
        return 'Accepted';
      case DossierStage.rejected:
        return 'Rejected';
      case DossierStage.declined:
        return 'Declined';
    }
  }

  bool get isClosed =>
      this == DossierStage.accepted ||
      this == DossierStage.rejected ||
      this == DossierStage.declined;
}

enum DossierThemeMode { system, light, dark }

@immutable
class FontOption {
  const FontOption(this.label, this.family);

  final String label;
  final String family;
}

const List<FontOption> dossierFonts = <FontOption>[
  FontOption('Newsreader', 'Newsreader'),
  FontOption('EB Garamond', 'EBGaramond'),
  FontOption('Source Serif 4', 'SourceSerif4'),
  FontOption('Lora', 'Lora'),
  FontOption('Libre Caslon Text', 'LibreCaslonText'),
  FontOption('Playfair Display', 'PlayfairDisplay'),
  FontOption('Fraunces', 'Fraunces'),
  FontOption('Geist', 'Geist'),
  FontOption('IBM Plex Sans', 'IBMPlexSans'),
  FontOption('Inter', 'Inter'),
  FontOption('Manrope', 'Manrope'),
  FontOption('Work Sans', 'WorkSans'),
  FontOption('Space Grotesk', 'SpaceGrotesk'),
  FontOption('Jost', 'Jost'),
  FontOption('Archivo Wide', 'Archivo'),
  FontOption('IBM Plex Mono', 'IBMPlexMono'),
  FontOption('JetBrains Mono', 'JetBrainsMono'),
];

@immutable
class AppearanceSettings {
  const AppearanceSettings({
    this.themeMode = DossierThemeMode.system,
    this.headingFont = 'Newsreader',
    this.bodyFont = 'Geist',
    this.noteFont = 'Caveat',
    this.textScale = 1.0,
    this.heavierText = false,
    this.reduceMotion = false,
    this.showDailyNote = true,
  });

  final DossierThemeMode themeMode;
  final String headingFont;
  final String bodyFont;
  final String noteFont;
  final double textScale;
  final bool heavierText;
  final bool reduceMotion;
  final bool showDailyNote;

  AppearanceSettings copyWith({
    DossierThemeMode? themeMode,
    String? headingFont,
    String? bodyFont,
    String? noteFont,
    double? textScale,
    bool? heavierText,
    bool? reduceMotion,
    bool? showDailyNote,
  }) {
    return AppearanceSettings(
      themeMode: themeMode ?? this.themeMode,
      headingFont: headingFont ?? this.headingFont,
      bodyFont: bodyFont ?? this.bodyFont,
      noteFont: noteFont ?? this.noteFont,
      textScale: textScale ?? this.textScale,
      heavierText: heavierText ?? this.heavierText,
      reduceMotion: reduceMotion ?? this.reduceMotion,
      showDailyNote: showDailyNote ?? this.showDailyNote,
    );
  }
}

class AppearanceController extends ChangeNotifier {
  AppearanceSettings _settings = const AppearanceSettings();

  AppearanceSettings get settings => _settings;

  Future<void> load() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final themeIndex = prefs.getInt('dossier.theme') ?? 0;
      final heading = prefs.getString('dossier.heading') ?? 'Newsreader';
      final body = prefs.getString('dossier.body') ?? 'Geist';
      final note = prefs.getString('dossier.note') ?? 'Caveat';
      _settings = AppearanceSettings(
        themeMode:
            DossierThemeMode.values[themeIndex
                .clamp(0, DossierThemeMode.values.length - 1)
                .toInt()],
        headingFont: _validFont(heading, 'Newsreader'),
        bodyFont: _validFont(body, 'Geist'),
        noteFont: note == 'Caveat' || _validFont(note, 'Caveat') == note
            ? note
            : 'Caveat',
        textScale: (prefs.getDouble('dossier.textScale') ?? 1.0)
            .clamp(0.9, 1.3)
            .toDouble(),
        reduceMotion: prefs.getBool('dossier.reduceMotion') ?? false,
        heavierText: prefs.getBool('dossier.heavierText') ?? false,
        showDailyNote: prefs.getBool('dossier.showDailyNote') ?? true,
      );
    } catch (_) {
      // A missing plugin must not prevent the demo from opening.
    }
    notifyListeners();
  }

  String _validFont(String value, String fallback) {
    return dossierFonts.any((font) => font.family == value) ? value : fallback;
  }

  Future<void> update(AppearanceSettings value, {bool persist = true}) async {
    _settings = value;
    notifyListeners();
    if (!persist) return;
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.setInt('dossier.theme', value.themeMode.index);
      await prefs.setString('dossier.heading', value.headingFont);
      await prefs.setString('dossier.body', value.bodyFont);
      await prefs.setString('dossier.note', value.noteFont);
      await prefs.setDouble('dossier.textScale', value.textScale);
      await prefs.setBool('dossier.heavierText', value.heavierText);
      await prefs.setBool('dossier.reduceMotion', value.reduceMotion);
      await prefs.setBool('dossier.showDailyNote', value.showDailyNote);
    } catch (_) {
      // Settings still apply for this session when storage is unavailable.
    }
  }
}

@immutable
class DossierPalette {
  const DossierPalette.light()
    : brightness = Brightness.light,
      paper = const Color(0xFFEEEBE4),
      surface = const Color(0xFFF4F2ED),
      card = const Color(0xFFFBFAF7),
      canvas = const Color(0xFFE8E5DE),
      input = const Color(0xFFFFFFFF),
      ink = const Color(0xFF1D1C1A),
      document = const Color(0xFF2B2A27),
      muted = const Color(0xFF69655D),
      faint = const Color(0xFFA29D94),
      primary = const Color(0xFF222222),
      onPrimary = const Color(0xFFFBFAF7),
      primaryHover = const Color(0xFF3A3936),
      line = const Color(0x141D1C1A),
      lineCard = const Color(0x1A1D1C1A),
      lineField = const Color(0x241D1C1A),
      lineInput = const Color(0x801D1C1A),
      lineControl = const Color(0x291D1C1A),
      hover = const Color(0x0D1D1C1A),
      selected = const Color(0x121D1C1A),
      navActive = const Color(0xFFFBFAF7),
      track = const Color(0x0F1D1C1A),
      danger = const Color(0xFF9A4A3A),
      dangerSurface = const Color(0xFFF9ECE8),
      warning = const Color(0xFF6B4F1A),
      warningSurface = const Color(0xFFF5EDD9),
      success = const Color(0xFF2F6B4A),
      note = const Color(0xFF6B5A3A),
      focus = const Color(0xFF1D1C1A),
      inverse = const Color(0xFF222222),
      onInverse = const Color(0xFFFBFAF7);

  const DossierPalette.dark()
    : brightness = Brightness.dark,
      paper = const Color(0xFF1A1917),
      surface = const Color(0xFF22201D),
      card = const Color(0xFF2A2825),
      canvas = const Color(0xFF141311),
      input = const Color(0xFF1E1C1A),
      ink = const Color(0xFFF0EDE7),
      document = const Color(0xFFE5E1D9),
      muted = const Color(0xFFAAA59C),
      faint = const Color(0xFF6E6961),
      primary = const Color(0xFFEBE7DF),
      onPrimary = const Color(0xFF1D1C1A),
      primaryHover = const Color(0xFFFFFFFF),
      line = const Color(0x12F0EDE7),
      lineCard = const Color(0x1AF0EDE7),
      lineField = const Color(0x24F0EDE7),
      lineInput = const Color(0x6BF0EDE7),
      lineControl = const Color(0x24F0EDE7),
      hover = const Color(0x12F0EDE7),
      selected = const Color(0x1AF0EDE7),
      navActive = const Color(0xFF2F2D29),
      track = const Color(0x14F0EDE7),
      danger = const Color(0xFFF87171),
      dangerSurface = const Color(0x343F2323),
      warning = const Color(0xFFFBBF24),
      warningSurface = const Color(0x343B2E1B),
      success = const Color(0xFF4ADE80),
      note = const Color(0xFFEADFC6),
      focus = const Color(0xFFF0EDE7),
      inverse = const Color(0xFF3B3834),
      onInverse = const Color(0xFFF0EDE7);

  final Brightness brightness;
  final Color paper;
  final Color surface;
  final Color card;
  final Color canvas;
  final Color input;
  final Color ink;
  final Color document;
  final Color muted;
  final Color faint;
  final Color primary;
  final Color onPrimary;
  final Color primaryHover;
  final Color line;
  final Color lineCard;
  final Color lineField;
  final Color lineInput;
  final Color lineControl;
  final Color hover;
  final Color selected;
  final Color navActive;
  final Color track;
  final Color danger;
  final Color dangerSurface;
  final Color warning;
  final Color warningSurface;
  final Color success;
  final Color note;
  final Color focus;
  final Color inverse;
  final Color onInverse;

  bool get isDark => brightness == Brightness.dark;

  Color stageColor(DossierStage stage) {
    switch (stage) {
      case DossierStage.draft:
        return isDark ? const Color(0xFF827C73) : const Color(0xFFA29D94);
      case DossierStage.sent:
        return const Color(0xFF6B8FC7);
      case DossierStage.screening:
        return const Color(0xFF5FA8A0);
      case DossierStage.interview:
        return const Color(0xFF9A82C3);
      case DossierStage.offer:
        return const Color(0xFFC59A4A);
      case DossierStage.accepted:
        return const Color(0xFF5A9B78);
      case DossierStage.rejected:
        return const Color(0xFFB96F5D);
      case DossierStage.declined:
        return isDark ? const Color(0xFF958F86) : const Color(0xFF6F6A62);
    }
  }

  Color stageTint(DossierStage stage) {
    return stageColor(stage).withValues(alpha: isDark ? 0.18 : 0.13);
  }
}

class DossierScope extends InheritedWidget {
  const DossierScope({
    super.key,
    required this.palette,
    required this.settings,
    required this.controller,
    required super.child,
  });

  final DossierPalette palette;
  final AppearanceSettings settings;
  final AppearanceController controller;

  static DossierScope of(BuildContext context) {
    final scope = context.dependOnInheritedWidgetOfExactType<DossierScope>();
    assert(scope != null, 'DossierScope is missing above this widget');
    return scope!;
  }

  @override
  bool updateShouldNotify(DossierScope oldWidget) => true;
}

bool dossierReduceMotion(BuildContext context) {
  return DossierScope.of(context).settings.reduceMotion ||
      MediaQuery.of(context).disableAnimations;
}

Duration dossierDuration(BuildContext context, Duration duration) {
  return dossierReduceMotion(context) ? Duration.zero : duration;
}

ThemeData buildDossierTheme(
  DossierPalette palette,
  AppearanceSettings settings,
) {
  final base = ThemeData(useMaterial3: true, brightness: palette.brightness);
  final colorScheme =
      ColorScheme.fromSeed(
        seedColor: palette.primary,
        brightness: palette.brightness,
      ).copyWith(
        primary: palette.primary,
        onPrimary: palette.onPrimary,
        secondary: palette.muted,
        onSecondary: palette.ink,
        error: palette.danger,
        onError: palette.onPrimary,
        surface: palette.surface,
        onSurface: palette.ink,
        surfaceContainerHighest: palette.card,
        onSurfaceVariant: palette.muted,
        outline: palette.lineInput,
        outlineVariant: palette.lineCard,
      );

  FontWeight appWeight(FontWeight weight) =>
      settings.heavierText && weight.value < FontWeight.w600.value
      ? FontWeight.w600
      : weight;

  TextStyle heading(double size, FontWeight weight, {double height = 1.15}) {
    return TextStyle(
      fontFamily: settings.headingFont,
      fontSize: size,
      fontWeight: appWeight(weight),
      height: height,
      letterSpacing: -0.02 * size,
      color: palette.ink,
    );
  }

  TextStyle body(double size, {FontWeight weight = FontWeight.w400}) {
    return TextStyle(
      fontFamily: settings.bodyFont,
      fontSize: size,
      fontWeight: appWeight(weight),
      height: 1.45,
      color: palette.ink,
    );
  }

  return base.copyWith(
    colorScheme: colorScheme,
    scaffoldBackgroundColor: palette.surface,
    canvasColor: palette.surface,
    dividerColor: palette.line,
    focusColor: palette.focus.withValues(alpha: 0.12),
    textTheme: base.textTheme.copyWith(
      displayLarge: heading(40, FontWeight.w400, height: 1.08),
      displayMedium: heading(34, FontWeight.w400),
      displaySmall: heading(30, FontWeight.w400),
      headlineLarge: heading(28, FontWeight.w500),
      headlineMedium: heading(24, FontWeight.w500),
      headlineSmall: heading(21, FontWeight.w500),
      titleLarge: heading(19, FontWeight.w500),
      titleMedium: body(16, weight: FontWeight.w600),
      titleSmall: body(14, weight: FontWeight.w600),
      bodyLarge: body(16),
      bodyMedium: body(14),
      bodySmall: body(12).copyWith(color: palette.muted),
      labelLarge: body(14, weight: FontWeight.w600),
      labelMedium: body(12, weight: FontWeight.w600),
      labelSmall: body(
        11,
        weight: FontWeight.w600,
      ).copyWith(color: palette.muted, letterSpacing: 0.08),
    ),
    appBarTheme: AppBarTheme(
      backgroundColor: palette.surface,
      foregroundColor: palette.ink,
      elevation: 0,
      scrolledUnderElevation: 0,
      centerTitle: false,
      titleTextStyle: heading(22, FontWeight.w500),
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: palette.input,
      hintStyle: body(14).copyWith(color: palette.muted),
      labelStyle: body(13).copyWith(color: palette.muted),
      contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 14),
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(8),
        borderSide: BorderSide(color: palette.lineInput),
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(8),
        borderSide: BorderSide(color: palette.lineInput),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(8),
        borderSide: BorderSide(color: palette.focus, width: 1.5),
      ),
    ),
    dividerTheme: DividerThemeData(color: palette.line, thickness: 1, space: 1),
    snackBarTheme: SnackBarThemeData(
      backgroundColor: palette.inverse,
      contentTextStyle: body(14).copyWith(color: palette.onInverse),
      behavior: SnackBarBehavior.floating,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
    ),
    tooltipTheme: TooltipThemeData(
      decoration: BoxDecoration(
        color: palette.inverse,
        borderRadius: BorderRadius.circular(8),
      ),
      textStyle: body(12).copyWith(color: palette.onInverse),
    ),
  );
}
