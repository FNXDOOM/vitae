import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';

import 'app_shell.dart';
import 'data/demo_data.dart';
import 'data/live_api.dart';
import 'design/tokens.dart';
import 'features/live_screen.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  if (kProfileMode && const bool.fromEnvironment('DOSSIER_FRAME_TIMINGS')) {
    WidgetsBinding.instance.addTimingsCallback((frames) {
      final samples = frames.map(
        (frame) =>
            '${frame.buildDuration.inMicroseconds}/${frame.rasterDuration.inMicroseconds}',
      );
      debugPrint('Vitae frames (build/raster us): ${samples.join(' ')}');
    });
  }
  final appearance = AppearanceController();
  await appearance.load();
  bool resumeLive = false;
  if (!kIsWeb) {
    try {
      resumeLive = await Device.load() != null;
    } catch (_) {
      // Show the secure-storage recovery screen rather than replacing a credential.
      resumeLive = true;
    }
  }
  runApp(
    DossierApp(
      controller: appearance,
      repository: DemoRepository(),
      resumeLive: resumeLive,
      browserOrigin: kIsWeb && const bool.fromEnvironment('VITAE_STANDALONE')
          ? Uri.base.origin
          : null,
    ),
  );
}

class DossierApp extends StatelessWidget {
  const DossierApp({
    super.key,
    required this.controller,
    required this.repository,
    this.resumeLive = false,
    this.apiFactory,
    this.browserOrigin,
  });

  final AppearanceController controller;
  final DemoRepository repository;
  final bool resumeLive;
  final LiveApi Function(String server)? apiFactory;
  final String? browserOrigin;

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: controller,
      builder: (context, child) {
        final settings = controller.settings;
        return MaterialApp(
          title: 'Vitae',
          debugShowCheckedModeBanner: false,
          theme: buildDossierTheme(const DossierPalette.light(), settings),
          darkTheme: buildDossierTheme(const DossierPalette.dark(), settings),
          themeMode: switch (settings.themeMode) {
            DossierThemeMode.system => ThemeMode.system,
            DossierThemeMode.light => ThemeMode.light,
            DossierThemeMode.dark => ThemeMode.dark,
          },
          builder: (context, child) {
            final media = MediaQuery.of(context);
            final brightness = settings.themeMode == DossierThemeMode.system
                ? media.platformBrightness
                : settings.themeMode == DossierThemeMode.light
                ? Brightness.light
                : Brightness.dark;
            final palette = brightness == Brightness.dark
                ? const DossierPalette.dark()
                : const DossierPalette.light();
            final systemScale = media.textScaler.scale(1);
            return DossierScope(
              palette: palette,
              settings: settings,
              controller: controller,
              child: MediaQuery(
                data: media.copyWith(
                  textScaler: TextScaler.linear(
                    systemScale * settings.textScale,
                  ),
                ),
                child: child ?? const SizedBox.shrink(),
              ),
            );
          },
          home: browserOrigin != null
              ? LiveScreen(browserOrigin: browserOrigin, apiFactory: apiFactory)
              : AppShell(
                  repository: repository,
                  resumeLive: resumeLive,
                  apiFactory: apiFactory,
                ),
        );
      },
    );
  }
}
