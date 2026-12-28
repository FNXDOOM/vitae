import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/pdf_archive.dart';

const filename = 'dossier-pdfs-2026-12-19.zip';

// One stored PDF with the data descriptor emitted by Go's ZIP writer.
Uint8List archive() {
  final path = ascii.encode('Studio/File.pdf');
  const header = [20, 0, 8, 0, 0, 0, 0, 0, 33, 0];
  const descriptor = [51, 148, 230, 63, 14, 0, 0, 0, 14, 0, 0, 0];
  return Uint8List.fromList([
    80,
    75,
    3,
    4,
    ...header,
    ...Uint8List(12),
    15,
    0,
    0,
    0,
    ...path,
    ...ascii.encode('%PDF-1.7\n%%EOF'),
    80,
    75,
    7,
    8,
    ...descriptor,
    80,
    75,
    1,
    2,
    20,
    0,
    ...header,
    ...descriptor,
    15,
    0,
    ...Uint8List(16),
    ...path,
    80,
    75,
    5,
    6,
    0,
    0,
    0,
    0,
    1,
    0,
    1,
    0,
    61,
    0,
    0,
    0,
    75,
    0,
    0,
    0,
    0,
    0,
  ]);
}

Future<PdfArchive> download(
  Uint8List data, {
  int? length,
  String name = filename,
}) {
  const origin = 'https://vitae.example';
  final client = MockClient.streaming((request, body) async {
    await body.drain<void>();
    return http.StreamedResponse(
      Stream.value(data),
      200,
      contentLength: length ?? data.length,
      headers: {
        'content-type': 'application/zip',
        'content-disposition': 'attachment; filename="$name"',
      },
    );
  });
  return LiveApi(origin, client: client).pdfArchive(
    Device(Uri.parse(origin), 'token'),
    'p1',
    Completer<void>().future,
  );
}

void main() {
  test(
    'only complete, bounded archives with safe PDF paths are accepted',
    () async {
      final valid = await download(archive());
      expect(valid.bytes, archive());
      expect(valid.count, 1);
      expect(valid.filename, filename);
      for (final length in [157, 159, 32 * 1024 * 1024 + 1]) {
        await expectLater(
          download(archive(), length: length),
          throwsFormatException,
        );
      }
      await expectLater(
        download(archive(), name: '../$filename'),
        throwsFormatException,
      );
      for (final index in [0, 8, 30, 45, 59, 63, 75, 95, 117, 136, 146, 152]) {
        final invalid = archive();
        invalid[index] ^= 1;
        await expectLater(
          download(invalid),
          throwsFormatException,
          reason: 'byte $index',
        );
      }
    },
  );

  for (final scenario in ['save', 'expire', 'invalidate']) {
    testWidgets('prepared ZIP: $scenario', (tester) async {
      final invalidated = Completer<void>();
      final original = archive();
      var saves = 0;
      Uint8List? saved;
      await tester.pumpWidget(
        MaterialApp(
          home: Builder(
            builder: (context) => TextButton(
              onPressed: () => showDialog<void>(
                context: context,
                builder: (_) => PdfArchiveDialog(
                  profileName: 'Studio',
                  current: () => !invalidated.isCompleted,
                  invalidated: invalidated.future,
                  prepare: (_) async =>
                      (bytes: original, filename: filename, count: 1),
                  save: (result) async {
                    saves++;
                    saved = result.bytes;
                    return saves == 1 ? null : Uri.file(filename);
                  },
                ),
              ),
              child: const Text('Open'),
            ),
          ),
        ),
      );
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Prepare ZIP'));
      await tester.pumpAndSettle();
      expect(saves, 0);
      expect(find.text('1 PDF in $filename'), findsOneWidget);
      if (scenario == 'save') {
        for (var i = 0; i < 2; i++) {
          await tester.tap(find.text('Save ZIP'));
          await tester.pumpAndSettle();
        }
        expect(saves, 2);
        expect(saved, same(original));
        expect(find.byType(PdfArchiveDialog), findsNothing);
      } else {
        if (scenario == 'expire') {
          await tester.pump(const Duration(minutes: 5));
          expect(find.textContaining('expired'), findsOneWidget);
        } else {
          invalidated.complete();
          await tester.pumpAndSettle();
          expect(find.textContaining('no longer available'), findsOneWidget);
        }
        expect(saves, 0);
        expect(find.text('Save ZIP'), findsNothing);
      }
    });
  }
}
