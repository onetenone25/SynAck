import 'dart:io';

import 'package:flutter/material.dart';

/// 握手 SynAck Design System — v2 "Swiss Precision Instrument"
///
/// Light Mode (Direction A): Warm architectural paper (#F4F2ED), clean sheet
/// (#FAF9F6), recessed well (#ECE9E2), crisp carbon ink primary (#121210),
/// hairline architectural rules (#D8D5CD), precision emerald signal (#157347),
/// and Braun vermilion alert (#B82B14).
///
/// Dark Mode (Direction B): Obsidian Precision Studio — layered matte graphite
/// (#121316 / #1A1C21 / #0D0E10), crisp silver ink primary (#ECEEF2), subtle
/// architectural hairlines (#2A2D35), emerald tunnel signal (#34D399).
///
/// Zero decorative gradients, zero glow, zero glassmorphism, zero card soup.
class SynAckColors {
  SynAckColors._();

  // Light Mode — Swiss Hardware Instrument (Direction A)
  static const Color lightPaper = Color(0xFFF4F2ED);
  static const Color lightSheet = Color(0xFFFAF9F6);
  static const Color lightWell = Color(0xFFECE9E2);
  static const Color lightContainer = Color(0xFFE3DFD6);
  static const Color lightInk = Color(0xFF121210);
  static const Color lightOnInk = Color(0xFFFAF9F6);
  static const Color lightMuted = Color(0xFF5C5A54);
  static const Color lightRule = Color(0xFFD8D5CD);
  static const Color lightRuleStrong = Color(0xFF8E8A80);
  static const Color lightEmerald = Color(0xFF157347);
  static const Color lightEmeraldContainer = Color(0xFFE4F2EA);
  static const Color lightSignal = Color(0xFFB82B14);
  static const Color lightSignalContainer = Color(0xFFFBEAE6);
  static const Color lightWarning = Color(0xFF9A5B00);
  static const Color lightWarningContainer = Color(0xFFFDF2DA);
  static const Color lightAccent = Color(0xFF1E4D8C);
  static const Color lightAccentContainer = Color(0xFFE7EEF8);

  // Dark Mode — Obsidian Precision Studio (Direction B)
  static const Color darkObsidian = Color(0xFF121316);
  static const Color darkGraphite = Color(0xFF1A1C21);
  static const Color darkRecessed = Color(0xFF0D0E10);
  static const Color darkContainer = Color(0xFF23262D);
  static const Color darkSilver = Color(0xFFECEEF2);
  static const Color darkOnSilver = Color(0xFF121316);
  static const Color darkSlate = Color(0xFF949AA8);
  static const Color darkHairline = Color(0xFF2A2D35);
  static const Color darkHairlineStrong = Color(0xFF666C7D);
  static const Color darkEmerald = Color(0xFF34D399);
  static const Color darkEmeraldContainer = Color(0xFF0E3326);
  static const Color darkSignal = Color(0xFFF87171);
  static const Color darkSignalContainer = Color(0xFF3B181A);
  static const Color darkWarning = Color(0xFFFBBF24);
  static const Color darkWarningContainer = Color(0xFF3A2A0A);
  static const Color darkAccent = Color(0xFF7DA8F0);
  static const Color darkAccentContainer = Color(0xFF1B2B44);
}

class SynAckPalette extends ThemeExtension<SynAckPalette> {
  const SynAckPalette({
    required this.surfaceLowest,
    required this.surfaceLow,
    required this.surfaceContainer,
    required this.outlineVariant,
    required this.outlineStrong,
    required this.success,
    required this.successContainer,
    required this.warning,
    required this.warningContainer,
    required this.errorContainer,
    required this.accent,
    required this.accentContainer,
    required this.onSurfaceVariant,
    required this.topHighlight,
  });

  /// Crisp primary sheet (#FAF9F6 light / #1A1C21 dark).
  final Color surfaceLowest;

  /// Recessed well / code box / drop zone (#ECE9E2 light / #0D0E10 dark).
  final Color surfaceLow;

  /// Progress track / subtle hover fill (#E3DFD6 light / #23262D dark).
  final Color surfaceContainer;

  /// 1px architectural hairline rule.
  final Color outlineVariant;

  /// Emphasized border for active/hovered controls.
  final Color outlineStrong;

  /// Precision emerald for live encrypted links, IPv6 ready, Hub.
  final Color success;
  final Color successContainer;

  /// Restrained amber for pending approvals / notices.
  final Color warning;
  final Color warningContainer;

  /// Vermilion signal error surface.
  final Color errorContainer;

  /// Secondary technical accent (multi-hop route highlight / links).
  final Color accent;
  final Color accentContainer;

  /// Muted architectural secondary text (WCAG AA >= 4.5:1).
  final Color onSurfaceVariant;

  /// Subtle 1px top highlight inside dark graphite surfaces.
  final Color topHighlight;

  static const light = SynAckPalette(
    surfaceLowest: SynAckColors.lightSheet,
    surfaceLow: SynAckColors.lightWell,
    surfaceContainer: SynAckColors.lightContainer,
    outlineVariant: SynAckColors.lightRule,
    outlineStrong: SynAckColors.lightRuleStrong,
    success: SynAckColors.lightEmerald,
    successContainer: SynAckColors.lightEmeraldContainer,
    warning: SynAckColors.lightWarning,
    warningContainer: SynAckColors.lightWarningContainer,
    errorContainer: SynAckColors.lightSignalContainer,
    accent: SynAckColors.lightAccent,
    accentContainer: SynAckColors.lightAccentContainer,
    onSurfaceVariant: SynAckColors.lightMuted,
    topHighlight: Color(0x99FFFFFF),
  );

  static const dark = SynAckPalette(
    surfaceLowest: SynAckColors.darkGraphite,
    surfaceLow: SynAckColors.darkRecessed,
    surfaceContainer: SynAckColors.darkContainer,
    outlineVariant: SynAckColors.darkHairline,
    outlineStrong: SynAckColors.darkHairlineStrong,
    success: SynAckColors.darkEmerald,
    successContainer: SynAckColors.darkEmeraldContainer,
    warning: SynAckColors.darkWarning,
    warningContainer: SynAckColors.darkWarningContainer,
    errorContainer: SynAckColors.darkSignalContainer,
    accent: SynAckColors.darkAccent,
    accentContainer: SynAckColors.darkAccentContainer,
    onSurfaceVariant: SynAckColors.darkSlate,
    topHighlight: Color(0x0FFFFFFF),
  );

  @override
  SynAckPalette copyWith({
    Color? surfaceLowest,
    Color? surfaceLow,
    Color? surfaceContainer,
    Color? outlineVariant,
    Color? outlineStrong,
    Color? success,
    Color? successContainer,
    Color? warning,
    Color? warningContainer,
    Color? errorContainer,
    Color? accent,
    Color? accentContainer,
    Color? onSurfaceVariant,
    Color? topHighlight,
  }) {
    return SynAckPalette(
      surfaceLowest: surfaceLowest ?? this.surfaceLowest,
      surfaceLow: surfaceLow ?? this.surfaceLow,
      surfaceContainer: surfaceContainer ?? this.surfaceContainer,
      outlineVariant: outlineVariant ?? this.outlineVariant,
      outlineStrong: outlineStrong ?? this.outlineStrong,
      success: success ?? this.success,
      successContainer: successContainer ?? this.successContainer,
      warning: warning ?? this.warning,
      warningContainer: warningContainer ?? this.warningContainer,
      errorContainer: errorContainer ?? this.errorContainer,
      accent: accent ?? this.accent,
      accentContainer: accentContainer ?? this.accentContainer,
      onSurfaceVariant: onSurfaceVariant ?? this.onSurfaceVariant,
      topHighlight: topHighlight ?? this.topHighlight,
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
      outlineStrong: Color.lerp(outlineStrong, other.outlineStrong, t)!,
      success: Color.lerp(success, other.success, t)!,
      successContainer: Color.lerp(successContainer, other.successContainer, t)!,
      warning: Color.lerp(warning, other.warning, t)!,
      warningContainer: Color.lerp(warningContainer, other.warningContainer, t)!,
      errorContainer: Color.lerp(errorContainer, other.errorContainer, t)!,
      accent: Color.lerp(accent, other.accent, t)!,
      accentContainer: Color.lerp(accentContainer, other.accentContainer, t)!,
      onSurfaceVariant: Color.lerp(onSurfaceVariant, other.onSurfaceVariant, t)!,
      topHighlight: Color.lerp(topHighlight, other.topHighlight, t)!,
    );
  }
}

class SynAckTheme {
  SynAckTheme._();

  static String? get _systemFontFamily {
    if (Platform.isWindows) return 'Microsoft YaHei UI';
    return null;
  }

  static List<String> get _sansFallback => const [
        'Microsoft YaHei UI',
        'Noto Sans CJK SC',
        'PingFang SC',
        'Inter',
        'Segoe UI',
        'sans-serif',
      ];

  static List<String> get _monoFallback => const [
        'Cascadia Mono',
        'IBM Plex Mono',
        'JetBrains Mono',
        'Consolas',
        'Roboto Mono',
        'DejaVu Sans Mono',
        'monospace',
      ];

  static TextStyle mono(
    BuildContext context, {
    double fontSize = 13,
    FontWeight fontWeight = FontWeight.w500,
    double letterSpacing = 0,
    Color? color,
    double? height,
  }) {
    return TextStyle(
      fontFamily: Platform.isWindows ? 'Cascadia Mono' : 'monospace',
      fontFamilyFallback: _monoFallback,
      fontSize: fontSize,
      fontWeight: fontWeight,
      letterSpacing: letterSpacing,
      height: height,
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
      primary: isDark ? SynAckColors.darkSilver : SynAckColors.lightInk,
      onPrimary: isDark ? SynAckColors.darkOnSilver : SynAckColors.lightOnInk,
      primaryContainer: isDark ? SynAckColors.darkContainer : SynAckColors.lightWell,
      onPrimaryContainer: isDark ? SynAckColors.darkSilver : SynAckColors.lightInk,
      secondary: isDark ? SynAckColors.darkAccent : SynAckColors.lightAccent,
      onSecondary: isDark ? SynAckColors.darkOnSilver : Colors.white,
      secondaryContainer: isDark ? SynAckColors.darkAccentContainer : SynAckColors.lightAccentContainer,
      onSecondaryContainer: isDark ? SynAckColors.darkAccent : SynAckColors.lightAccent,
      error: isDark ? SynAckColors.darkSignal : SynAckColors.lightSignal,
      onError: isDark ? SynAckColors.darkOnSilver : Colors.white,
      surface: isDark ? SynAckColors.darkObsidian : SynAckColors.lightPaper,
      onSurface: isDark ? SynAckColors.darkSilver : SynAckColors.lightInk,
      outline: isDark ? SynAckColors.darkHairlineStrong : SynAckColors.lightRuleStrong,
      outlineVariant: palette.outlineVariant,
    );

    final baseText = ThemeData(brightness: brightness, useMaterial3: true).textTheme.apply(
          fontFamily: _systemFontFamily,
          fontFamilyFallback: _sansFallback,
          bodyColor: colorScheme.onSurface,
          displayColor: colorScheme.onSurface,
        );

    return ThemeData(
      useMaterial3: true,
      brightness: brightness,
      fontFamily: _systemFontFamily,
      fontFamilyFallback: _sansFallback,
      colorScheme: colorScheme,
      textTheme: baseText.copyWith(
        headlineSmall: baseText.headlineSmall?.copyWith(
          fontSize: 20,
          fontWeight: FontWeight.w600,
          letterSpacing: -0.3,
          height: 1.3,
        ),
        titleMedium: baseText.titleMedium?.copyWith(
          fontSize: 15.5,
          fontWeight: FontWeight.w600,
          letterSpacing: -0.15,
          height: 1.35,
        ),
        titleSmall: baseText.titleSmall?.copyWith(
          fontSize: 13.5,
          fontWeight: FontWeight.w600,
          letterSpacing: 0,
          height: 1.35,
        ),
        bodyMedium: baseText.bodyMedium?.copyWith(
          fontSize: 13.5,
          height: 1.45,
        ),
        bodySmall: baseText.bodySmall?.copyWith(
          fontSize: 12.2,
          height: 1.45,
        ),
        labelMedium: baseText.labelMedium?.copyWith(
          fontSize: 11.5,
          fontWeight: FontWeight.w600,
          letterSpacing: 0.4,
        ),
        labelSmall: baseText.labelSmall?.copyWith(
          fontSize: 11,
          fontWeight: FontWeight.w500,
          letterSpacing: 0.2,
        ),
      ),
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
          borderRadius: BorderRadius.circular(8),
          side: BorderSide(color: palette.outlineVariant, width: 1),
        ),
      ),
      filledButtonTheme: FilledButtonThemeData(
        style: FilledButton.styleFrom(
          elevation: 0,
          backgroundColor: colorScheme.primary,
          foregroundColor: colorScheme.onPrimary,
          disabledBackgroundColor: palette.surfaceContainer,
          disabledForegroundColor: palette.onSurfaceVariant.withValues(alpha: 0.6),
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
          minimumSize: const Size(0, 42),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
          textStyle: const TextStyle(fontSize: 13, fontWeight: FontWeight.w600),
        ),
      ),
      outlinedButtonTheme: OutlinedButtonThemeData(
        style: OutlinedButton.styleFrom(
          elevation: 0,
          foregroundColor: colorScheme.onSurface,
          backgroundColor: palette.surfaceLowest,
          side: BorderSide(color: palette.outlineStrong, width: 1),
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
          minimumSize: const Size(0, 42),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
          textStyle: const TextStyle(fontSize: 13, fontWeight: FontWeight.w500),
        ),
      ),
      textButtonTheme: TextButtonThemeData(
        style: TextButton.styleFrom(
          foregroundColor: colorScheme.onSurface,
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
          minimumSize: const Size(0, 36),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
          textStyle: const TextStyle(fontSize: 12.5, fontWeight: FontWeight.w500),
        ),
      ),
      switchTheme: SwitchThemeData(
        thumbColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) {
            return isDark ? SynAckColors.darkObsidian : SynAckColors.lightSheet;
          }
          return palette.onSurfaceVariant;
        }),
        trackColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) {
            return palette.success;
          }
          return palette.surfaceContainer;
        }),
        trackOutlineColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) {
            return Colors.transparent;
          }
          return palette.outlineStrong;
        }),
      ),
      checkboxTheme: CheckboxThemeData(
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(4)),
        side: BorderSide(color: palette.outlineStrong, width: 1.4),
        fillColor: WidgetStateProperty.resolveWith((states) {
          if (states.contains(WidgetState.selected)) return colorScheme.primary;
          return Colors.transparent;
        }),
        checkColor: WidgetStatePropertyAll(colorScheme.onPrimary),
      ),
      inputDecorationTheme: InputDecorationTheme(
        filled: true,
        fillColor: palette.surfaceLow,
        isDense: true,
        contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 12),
        hintStyle: TextStyle(color: palette.onSurfaceVariant, fontSize: 12.5),
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.outlineStrong),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.outlineStrong),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: colorScheme.primary, width: 1.5),
        ),
      ),
      dialogTheme: DialogThemeData(
        backgroundColor: palette.surfaceLowest,
        elevation: 0,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(10),
          side: BorderSide(color: palette.outlineVariant, width: 1),
        ),
      ),
      snackBarTheme: SnackBarThemeData(
        behavior: SnackBarBehavior.floating,
        backgroundColor: colorScheme.primary,
        contentTextStyle: TextStyle(color: colorScheme.onPrimary, fontSize: 13),
        actionTextColor: isDark ? SynAckColors.lightEmerald : SynAckColors.lightEmeraldContainer,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
        elevation: 0,
      ),
      navigationBarTheme: NavigationBarThemeData(
        height: 62,
        backgroundColor: palette.surfaceLowest,
        elevation: 0,
        indicatorColor: palette.surfaceLow,
        labelBehavior: NavigationDestinationLabelBehavior.alwaysShow,
      ),
      segmentedButtonTheme: SegmentedButtonThemeData(
        style: SegmentedButton.styleFrom(
          selectedBackgroundColor: colorScheme.primary,
          selectedForegroundColor: colorScheme.onPrimary,
          backgroundColor: palette.surfaceLow,
          foregroundColor: palette.onSurfaceVariant,
          side: BorderSide(color: palette.outlineVariant),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
        ),
      ),
    );
  }
}

extension SynAckContextExt on BuildContext {
  SynAckPalette get palette => Theme.of(this).extension<SynAckPalette>() ?? SynAckPalette.light;
}
