import 'dart:convert';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/profile_photo.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:image/image.dart' as img;

void main() {
  const server = 'https://dossier.example';
  testWidgets(
    'portrait exports only the selected 3:4 region as a bounded JPEG',
    (tester) async {
      final source = img.Image(width: 120, height: 80);
      for (final pixel in source) {
        pixel.r = pixel.x < 60 ? 255 : 0;
        pixel.b = pixel.x >= 60 ? 255 : 0;
      }
      final result = await tester.runAsync(() async {
        final image = await decodePortrait(img.encodePng(source));
        try {
          return await PortraitCrop(image, 1, 1, .5).export();
        } finally {
          image.dispose();
        }
      });
      expect(result, startsWith('data:image/jpeg;base64,'));
      expect(result!.length, lessThanOrEqualTo(700000));
      final decoded = img.decodeJpg(base64Decode(result.split(',').last))!;
      expect((decoded.width, decoded.height), (720, 960));
      expect(decoded.getPixel(30, 480).b, greaterThan(240));
      expect(decoded.getPixel(30, 480).r, lessThan(10));
    },
  );
  testWidgets('photo Undo submits the original visibility and removal key', (
    tester,
  ) async {
    const source = 'data:image/png;base64,iVBORwAAA';
    final writes = <http.Request>[];
    final api = LiveApi(
      server,
      client: MockClient((r) async {
        if (r.method == 'GET') {
          return http.Response(
            jsonEncode({
              'profileId': 'p1',
              'revision': (writes.isEmpty ? 'a' : 'b') * 64,
              'src': writes.isEmpty ? source : '',
              'onResumes': writes.isNotEmpty,
            }),
            200,
          );
        }
        writes.add(r);
        return http.Response('', 204);
      }),
    );
    addTearDown(api.close);
    await tester.pumpWidget(
      MaterialApp(
        home: ProfilePhotoScreen(
          api: api,
          device: Device(Uri.parse(server), 'token'),
          profile: 'p1',
          writable: true,
          canRestore: true,
        ),
      ),
    );
    await tester.pumpAndSettle();
    for (final label in [
      'Remove photo',
      'Save',
      'Confirm',
      'Undo photo removal',
      'Confirm',
    ]) {
      await tester.ensureVisible(find.text(label));
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
    }
    expect(writes.length, 2);
    expect(jsonDecode(writes.last.body), {
      'action': 'RESTORE',
      'revision': 'b' * 64,
      'src': source,
      'onResumes': false,
      'confirmShared': true,
      'removalKey': writes.first.headers['idempotency-key'],
    });
  });
  for (final mode in ['reader', 'visibility', 'remove']) {
    testWidgets('shared photo $mode', (tester) async {
      final writes = <Json>[];
      // Damaged legacy images can still be hidden or removed without reuploading.
      const src = 'data:image/png;base64,iVBORwAAA';
      final api = LiveApi(
        server,
        client: MockClient((r) async {
          expect(r.url.path, '/api/mobile/v1/profile/photo');
          expect(r.url.queryParameters, {'profileId': 'p1'});
          if (r.method == 'GET') {
            return http.Response(
              jsonEncode({
                'profileId': 'p1',
                'revision': 'a' * 64,
                'src': src,
                'onResumes': true,
              }),
              200,
            );
          }
          expect(r.headers['Idempotency-Key'], isNotEmpty);
          writes.add(jsonDecode(r.body) as Json);
          return http.Response('', 409);
        }),
      );
      await tester.pumpWidget(
        MaterialApp(
          home: ProfilePhotoScreen(
            api: api,
            device: Device(Uri.parse(server), 'token'),
            profile: 'p1',
            writable: mode != 'reader',
          ),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(String text) async {
        await tester.ensureVisible(find.text(text));
        await tester.tap(find.text(text));
        await tester.pumpAndSettle();
      }

      if (mode == 'reader') {
        expect(find.text('Save'), findsNothing);
        expect(find.text('Choose another photo'), findsNothing);
        expect(
          tester.widget<SwitchListTile>(find.byType(SwitchListTile)).onChanged,
          isNull,
        );
        return;
      }
      if (mode == 'remove') {
        await tap('Remove photo');
        await tap('Undo changes');
        expect(writes, isEmpty);
        await tap('Remove photo');
      } else {
        await tap('Show on resumes');
      }
      await tap('Save');
      await tap('Cancel');
      expect(writes, isEmpty);
      await tap('Save');
      await tap('Confirm');
      expect(writes.single, {
        'revision': 'a' * 64,
        'confirmShared': true,
        'action': mode == 'remove' ? 'REMOVE' : 'VISIBILITY',
        if (mode == 'visibility') 'onResumes': false,
      });
      expect(find.text('Reload photo'), findsOneWidget);
    });
  }
}
