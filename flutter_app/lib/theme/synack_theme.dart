import 'dart:io';

import 'package:flutter/material.dart';

/// Strict implementation of the Stitch-approved "握手 SynAck Design System"
/// (DESIGN.md, project 15403036023157972539).
///
/// Minimalist Native Utility:
/// - Crisp neutral surfaces, 1px hairline borders, zero decorative gradients,
///   zero heavy drop shadows, zero glassmorphism clutter.
/// - Single restrained tech-blue brand accent (#004CAE / #1A64D6).
/// - Tabular monospaced numerals for fingerprints, 12-digit codes, IPv6, speeds.
class SynAckColors {
  SynAckColors._();

  static const Color brandBlue = Color(0xFF1A64D6);

  // Light tokens
  static const Color lightPrimary = Color(0xFF004CAE);
  static const Color lightOnPrimary = Color(0xFFFFFFFF);
  static const Color lightPrimaryContainer = Color(0xFFD9E2FF);
  static const Color lightOnPrimaryContainer = Color(0xFF001944);
  static const Color lightSuccess = Color(0xFF146C2E);
  static const Color lightSuccessContainer = Color(0xFFE6F4EA);
  static const Color lightWarning = Color(0xFF9A5B00);
  static const Color lightWarningContainer = Color(0xFFFEF3C7);
  static const Color lightError = Color(0xFFBA1A1A);
  static const Color lightErrorContainer = Color(0xFFFFDAD6);
  static const Color lightSurface = Color(0xFFF7F8FA);
  static const Color lightSurfaceLowest = Color(0xFFFFFFFF);
  static const Color lightSurfaceLow = Color(0xFFF1F3F6);
  static const Color lightSurfaceContainer = Color(0xFFEAECEF);
  static const Color lightOnSurface = Color(0xFF16181D);
  static const Color lightOnSurfaceVariant = Color(0xFF4A4F5C);
  static const Color lightOutline = Color(0xFF747A88);
  static const Color lightOutlineVariant = Color(0xFFDCE0E8);

  // Dark tokens
  static const Color darkPrimary = Color(0xFFAFC6FF);
  static const Color darkOnPrimary = Color(0xFF002D6D);
  static const Color darkPrimaryContainer = Color(0xFF004299);
  static const Color darkOnPrimaryContainer = Color(0xFFD9E2FF);
  static const Color darkSuccess = Color(0xFF6DD58C);
  static const Color darkSuccessContainer = Color(0xFF0F5223);
  static const Color darkWarning = Color(0xFFFBBF24);
  static const Color darkWarningContainer = Color(0xFF693E00);
  static const Color darkError = Color(0xFFFFB4AB);
  static const Color darkErrorContainer = Color(0xFF93000A);
  static const Color darkSurface = Color(0xFF111318);
  static const Color darkSurfaceLowest = Color(0xFF0C0E12);
  static const Color darkSurfaceLow = Color(0xFF171A21);
  static const Color darkSurfaceContainer = Color(0xFF1D2028);
  static const Color darkOnSurface = Color(0xFFE4E6EB);
  static const Color darkOnSurfaceVariant = Color(0xFFA8AEBC);
  static const Color darkOutline = Color(0xFF7D8494);
  static const Color darkOutlineVariant = Color(0xFF2C313C);
}

class SynAckPalette extends ThemeExtension<SynAckPalette> {
  const SynAckPalette({
    required this.surfaceLowest,
    required this.surfaceLow,
    required this.surfaceContainer,
    required this.outlineVariant,
    required this.success,
    required this.successContainer,
    required this.warning,
    required this.warningContainer,
    required this.errorContainer,
    required this.onSurfaceVariant,
  });

  final Color surfaceLowest;
  final Color surfaceLow;
  final Color surfaceContainer;
  final Color outlineVariant;
  final Color success;
  final Color successContainer;
  final Color warning;
  final Color warningContainer;
  final Color errorContainer;
  final Color onSurfaceVariant;

  static const light = SynAckPalette(
    surfaceLowest: SynAckColors.lightSurfaceLowest,
    surfaceLow: SynAckColors.lightSurfaceLow,
    surfaceContainer: SynAckColors.lightSurfaceContainer,
    outlineVariant: SynAckColors.lightOutlineVariant,
    success: SynAckColors.lightSuccess,
    successContainer: SynAckColors.lightSuccessContainer,
    warning: SynAckColors.lightWarning,
    warningContainer: SynAckColors.lightWarningContainer,
    errorContainer: SynAckColors.lightErrorContainer,
    onSurfaceVariant: SynAckColors.lightOnSurfaceVariant,
  );

  static const dark = SynAckPalette(
    surfaceLowest: SynAckColors.darkSurfaceLowest,
    surfaceLow: SynAckColors.darkSurfaceLow,
    surfaceContainer: SynAckColors.darkSurfaceContainer,
    outlineVariant: SynAckColors.darkOutlineVariant,
    success: SynAckColors.darkSuccess,
    successContainer: SynAckColors.darkSuccessContainer,
    warning: SynAckColors.darkWarning,
    warningContainer: SynAckColors.darkWarningContainer,
    errorContainer: SynAckColors.darkErrorContainer,
    onSurfaceVariant: SynAckColors.darkOnSurfaceVariant,
  );

  @override
  SynAckPalette copyWith({
    Color? surfaceLowest,
    Color? surfaceLow,
    Color? surfaceContainer,
    Color? outlineVariant,
    Color? success,
    Color? successContainer,
    Color? warning,
    Color? warningContainer,
    Color? errorContainer,
    Color? onSurfaceVariant,
  }) {
    return SynAckPalette(
      surfaceLowest: surfaceLowest ?? this.surfaceLowest,
      surfaceLow: surfaceLow ?? this.surfaceLow,
      surfaceContainer: surfaceContainer ?? this.surfaceContainer,
      outlineVariant: outlineVariant ?? this.outlineVariant,
      success: success ?? this.success,
      successContainer: successContainer ?? this.successContainer,
      warning: warning ?? this.warning,
      warningContainer: warningContainer ?? this.warningContainer,
      errorContainer: errorContainer ?? this.errorContainer,
      onSurfaceVariant: onSurfaceVariant ?? this.onSurfaceVariant,
    );
  }

  @override
  SynAckPalette lerp(ThemeExtension<SynAckPalette>? other, double t) {
    if (other is! SynAckPalette) return this;
    return SynAckPalette(
      surfaceLowest: Color.lerp(surfaceLowest, other.surfaceLowest, t)!,
      surfaceLow: Color.lerp(surfaceLow, other.surfaceLow, t)!,
      surfaceContainer: Color.lerp(surfaceContainer, other.surfaceContainer, t)!,
      outlineVariant: Color.lerp(outlineVariant, other.outlineVariant, t)!,
      success: Color.lerp(success, other.success, t)!,
      successContainer: Color.lerp(successContainer, other.successContainer, t)!,
      warning: Color.lerp(warning, other.warning, t)!,
      warningContainer: Color.lerp(warningContainer, other.warningContainer, t)!,
      errorContainer: Color.lerp(errorContainer, other.errorContainer, t)!,
      onSurfaceVariant: Color.lerp(onSurfaceVariant, other.onSurfaceVariant, t)!,
    );
  }
}

class SynAckTheme {
  SynAckTheme._();

  static String? get _systemFontFamily {
    if (Platform.isWindows) return 'Microsoft YaHei UI';
    return null;
  }

  static List<String> get _monoFallback => const [
        'Cascadia Mono',
        'Consolas',
        'Roboto Mono',
        'monospace',
      ];

  static TextStyle mono(
    BuildContext context, {
    double fontSize = 13,
    FontWeight fontWeight = FontWeight.w500,
    double letterSpacing = 0,
    Color? color,
  }) {
    return TextStyle(
      fontFamily: 'Consolas',
      fontFamilyFallback: _monoFallback,
      fontSize: fontSize,
      fontWeight: fontWeight,
      letterSpacing: letterSpacing,
      color: color ?? Theme.of(context).colorScheme.onSurface,
      fontFeatures: const [FontFeature.tabularFigures()],
    );
  }

  static ThemeData light() => _build(Brightness.light);
  static ThemeData dark() => _build(Brightness.dark);

  static ThemeData _build(Brightness brightness) {
    final isDark = brightness == Brightness.dark;
    final palette = isDark ? SynAckPalette.dark : SynAckPalette.light;
    final colorScheme = ColorScheme(
      brightness: brightness,
      primary: isDark ? SynAckColors.darkPrimary : SynAckColors.lightPrimary,
      onPrimary: isDark ? SynAckColors.darkOnPrimary : SynAckColors.lightOnPrimary,
      primaryContainer: isDark ? SynAckColors.darkPrimaryContainer : SynAckColors.lightPrimaryContainer,
      onPrimaryContainer: isDark ? SynAckColors.darkOnPrimaryContainer : SynAckColors.lightOnPrimaryContainer,
      secondary: isDark ? const Color(0xFFB3C6F8) : const Color(0xFF4B5E8A),
      onSecondary: isDark ? const Color(0xFF1B2F59) : Colors.white,
      error: isDark ? SynAckColors.darkError : SynAckColors.lightError,
      onError: isDark ? const Color(0xFF690005) : Colors.white,
      surface: isDark ? SynAckColors.darkSurface : SynAckColors.lightSurface,
      onSurface: isDark ? SynAckColors.darkOnSurface : SynAckColors.lightOnSurface,
      outline: isDark ? SynAckColors.darkOutline : SynAckColors.lightOutline,
      outlineVariant: palette.outlineVariant,
    );

    return ThemeData(
      useMaterial3: true,
      brightness: brightness,
      fontFamily: _systemFontFamily,
      colorScheme: colorScheme,
      scaffoldBackgroundColor: colorScheme.surface,
      extensions: [palette],
      dividerTheme: DividerThemeData(
        color: palette.outlineVariant,
        thickness: 1,
        space: 1,
      ),
      cardTheme: CardThemeData(
        color: palette.surfaceLowest,
        elevation: 0,
        margin: EdgeInsets.zero,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(10),
          side: BorderSide(color: palette.outlineVariant, width: 1),
        ),
      ),
      filledButtonTheme: FilledButtonThemeData(
        style: FilledButton.styleFrom(
          elevation: 0,
          backgroundColor: colorScheme.primary,
          foregroundColor: colorScheme.onPrimary,
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
          minimumSize: const Size(0, 40),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(8)),
          textStyle: const TextStyle(fontSize: 13.5, fontWeight: FontWeight.w500),
        ),
      ),
      outlinedButtonTheme: OutlinedButtonThemeData(
        style: OutlinedButton.styleFrom(
          elevation: 0,
          foregroundColor: colorScheme.onSurface,
          backgroundColor: palette.surfaceLowest,
          side: BorderSide(color: palette.outlineVariant, width: 1),
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
          minimumSize: const Size(0, 40),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(8)),
          textStyle: const TextStyle(fontSize: 13.5, fontWeight: FontWeight.w500),
        ),
      ),
      textButtonTheme: TextButtonThemeData(
        style: TextButton.styleFrom(
          foregroundColor: colorScheme.primary,
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
          textStyle: const TextStyle(fontSize: 13, fontWeight: FontWeight.w500),
        ),
      ),
      inputDecorationTheme: InputDecorationTheme(
        filled: true,
        fillColor: palette.surfaceLow,
        isDense: true,
        contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 12),
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(8),
          borderSide: BorderSide(color: palette.outlineVariant),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(8),
          borderSide: BorderSide(color: palette.outlineVariant),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(8),
          borderSide: BorderSide(color: colorScheme.primary, width: 1.5),
        ),
      ),
      dialogTheme: DialogThemeData(
        backgroundColor: palette.surfaceLowest,
        elevation: 0,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(12),
          side: BorderSide(color: palette.outlineVariant, width: 1),
        ),
      ),
      navigationBarTheme: NavigationBarThemeData(
        height: 64,
        backgroundColor: palette.surfaceLowest,
        elevation: 0,
        indicatorColor: colorScheme.primaryContainer.withValues(alpha: 0.7),
        labelBehavior: NavigationDestinationLabelBehavior.alwaysShow,
      ),
    );
  }
}

extension SynAckContextExt on BuildContext {
  SynAckPalette get palette => Theme.of(this).extension<SynAckPalette>() ?? SynAckPalette.light;
}
