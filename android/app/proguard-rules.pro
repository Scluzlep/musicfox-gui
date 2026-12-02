-keep class org.gioui.** { *; }
-keepclassmembers class org.gioui.** {
    native <methods>;
    <methods>;
}
-keep class com.scluzlep.musicfox.** { *; }
-keepclassmembers class com.scluzlep.musicfox.MusicFoxBridge {
    native <methods>;
    public static <methods>;
}
-dontwarn org.gioui.**
