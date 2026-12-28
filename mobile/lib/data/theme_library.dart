part of 'live_api.dart';

typedef ThemeLibrary = ({
  String revision,
  String baseId,
  Map<String, Json> themes,
  Map<String, String> fonts,
});

const themeOptions = {
  'layout': ['SINGLE', 'SIDE_HEADINGS', 'SPLIT', 'SPLIT_END', 'COLUMNS'],
  'align': ['LEFT', 'CENTER'],
  'headingStyle': ['RULE', 'CAPS', 'PLAIN', 'BAR', 'BAND', 'WIDE', 'BOLD_RULE'],
  'density': ['COMPACT', 'REGULAR', 'AIRY'],
  'headerStyle': ['PLAIN', 'BANNER'],
  'sidebarStyle': ['PLAIN', 'TINTED', 'DARK'],
  'dateStyle': ['INLINE', 'TIMELINE'],
  'photoShape': [
    'CIRCLE',
    'ROUNDED',
    'SQUARE',
    'PORTRAIT',
    'ROUNDED_PORTRAIT',
    'ARCH',
    'DISC',
  ],
  'photoPosition': ['HEADER_END', 'HEADER_START', 'ABOVE_NAME', 'SIDEBAR'],
  'photoSize': ['REGULAR', 'LARGE'],
  'pageStyle': ['WHITE', 'TINT', 'FADE_DOWN', 'FADE_ACROSS'],
  'nameStyle': ['REGULAR', 'LARGE', 'LARGE_CAPS'],
  'languageStyle': ['WORDS', 'DOTS', 'LINE', 'TABLE'],
};
const themeFlags = {
  'edgeBar': 'Edge bar',
  'verticalWord': 'Vertical word',
  'glow': 'Glow',
  'quoteMark': 'Quotation mark',
  'scriptHeadline': 'Script headline',
  'keepsLayout': 'Keep this layout for tailored résumés',
};
final _lookKeys = {
  'name',
  'headFont',
  'bodyFont',
  'accent',
  'highlight',
  'word',
  ...themeOptions.keys,
  ...themeFlags.keys,
};
final _colorCode = RegExp(r'^#[a-fA-F0-9]{6}$');

bool validThemeLook(Json look, Map<String, String> fonts) {
  return look.length == _lookKeys.length &&
      look.keys.every(_lookKeys.contains) &&
      look['name'] is String &&
      (look['name'] as String).trim().runes.length <= 60 &&
      look['word'] is String &&
      (look['word'] as String)
              .trim()
              .replaceAll(RegExp(r'\s+'), ' ')
              .runes
              .length <=
          24 &&
      look['accent'] is String &&
      _colorCode.hasMatch(look['accent']) &&
      look['highlight'] is String &&
      (look['highlight'] == '' || _colorCode.hasMatch(look['highlight'])) &&
      fonts.containsKey(look['headFont']) &&
      fonts.containsKey(look['bodyFont']) &&
      themeFlags.keys.every((k) => look[k] is bool) &&
      themeOptions.entries.every((item) => item.value.contains(look[item.key]));
}

Json themeLook(Json theme) => {for (final key in _lookKeys) key: theme[key]};

String themeFileName(String name) {
  final stem = name
      .replaceAll(
        RegExp(r'[\\/:*?"<>|\x00-\x1f\x7f\u202a-\u202e\u2066-\u2069]+'),
        ' ',
      )
      .replaceAll(RegExp(r'\s+'), ' ')
      .trim();
  final unsafe =
      stem.isEmpty ||
      stem.startsWith('.') ||
      RegExp(
        r'^(con|prn|aux|nul|com[1-9]|lpt[1-9])\s*(\.|$)',
        caseSensitive: false,
      ).hasMatch(stem);
  return '${unsafe ? 'Theme' : stem}.dossier-theme.json';
}

Uint8List themeFileBytes(Json look) => utf8.encode(
  const JsonEncoder.withIndent('  ').convert({
    'format': 'dossier-theme',
    'version': 4,
    'theme': themeLook(look),
  }),
);

// Screen the selected file locally before asking to submit it. Keep the
// original JSON so the server can detect duplicate field names.
Future<String> readThemeFile(Stream<Uint8List> chunks) async {
  final bytes = BytesBuilder(copy: false);
  await for (final chunk in chunks) {
    if (bytes.length + chunk.length > 16384) {
      throw const FormatException('Theme file exceeds 16 KiB.');
    }
    bytes.add(chunk);
  }
  final raw = utf8.decode(bytes.takeBytes());
  final data = jsonDecode(raw);
  if (data is! Json ||
      data.length != 3 ||
      data['format'] != 'dossier-theme' ||
      data['version'] is! int ||
      data['version'] < 1 ||
      data['version'] > 4 ||
      data['theme'] is! Json ||
      data['theme']['name'] is! String ||
      !(data['theme'] as Json).keys.every(_lookKeys.contains)) {
    throw const FormatException('Invalid theme file.');
  }
  return raw;
}

extension LiveThemes on LiveApi {
  Future<ThemeLibrary> themes(Device device, String profile) async {
    final data = await _request(
      'GET',
      'profile/themes',
      device: device,
      query: {'profileId': profile},
      expectedStatuses: {200},
    );
    _expectProjectionFields(data, {
      'profileId',
      'revision',
      'baseId',
      'themes',
      'fonts',
    });
    final revision = _requiredProjectionString(data, 'revision');
    final base = _requiredProjectionString(data, 'baseId');
    final fonts = _pdfChoices(data['fonts']);
    final rows = List<Json>.from(data['themes'] as List);
    final choices = _pdfChoices(rows);
    if (data['profileId'] != profile ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        (base != 'editorial' && !choices.containsKey(base)) ||
        fonts.isEmpty) {
      throw const FormatException('Invalid theme library.');
    }
    for (final row in rows) {
      _expectProjectionFields(row, {'id', 'builtIn', ..._lookKeys});
      if (row['builtIn'] is! bool || !validThemeLook(themeLook(row), fonts)) {
        throw const FormatException('Invalid theme.');
      }
    }
    return (
      revision: revision,
      baseId: base,
      themes: {for (final row in rows) row['id'] as String: row},
      fonts: fonts,
    );
  }

  Future<void> changeTheme(Device device, String profile, Json body) =>
      _saveResumePreference(device, profile, 'themes', body);
}
