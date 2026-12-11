using System.Windows;
using System.Windows.Media;
using System.Windows.Media.Animation;

namespace ParentalControl.Shared;

public static class Motion
{
    /// <summary>False when Windows "Animation effects" is off: then nothing animates.</summary>
    public static bool Enabled => SystemParameters.ClientAreaAnimation;

    public static readonly DependencyProperty PressScaleProperty = DependencyProperty.RegisterAttached(
        "PressScale", typeof(bool), typeof(Motion), new PropertyMetadata(false, OnPressScaleChanged));

    public static bool GetPressScale(DependencyObject element) => (bool)element.GetValue(PressScaleProperty);

    public static void SetPressScale(DependencyObject element, bool value) => element.SetValue(PressScaleProperty, value);

    private static void OnPressScaleChanged(DependencyObject d, DependencyPropertyChangedEventArgs e)
    {
        if (d is not System.Windows.Controls.Primitives.ButtonBase button) return;

        button.PreviewMouseLeftButtonDown -= Press;
        button.PreviewMouseLeftButtonUp -= Release;
        button.LostMouseCapture -= Release;
        button.MouseLeave -= Release;
        if (!(bool)e.NewValue) return;

        // Mouse only: keyboard presses act at once.
        button.PreviewMouseLeftButtonDown += Press;
        button.PreviewMouseLeftButtonUp += Release;
        button.LostMouseCapture += Release;
        button.MouseLeave += Release;
    }

    private static void Press(object sender, RoutedEventArgs e)
    {
        if (Enabled) ScaleTo((FrameworkElement)sender, 0.97);
    }

    private static void Release(object sender, RoutedEventArgs e)
    {
        var element = (FrameworkElement)sender;
        if (element.RenderTransform is ScaleTransform) ScaleTo(element, 1);
    }

    private static void ScaleTo(FrameworkElement element, double to)
    {
        if (element.RenderTransform is not ScaleTransform { IsFrozen: false } scale)
        {
            scale = new ScaleTransform(1, 1);
            element.RenderTransformOrigin = new System.Windows.Point(0.5, 0.5);
            element.RenderTransform = scale;
        }

        var animation = new DoubleAnimationUsingKeyFrames();
        animation.KeyFrames.Add(new SplineDoubleKeyFrame(
            to, KeyTime.FromTimeSpan(TimeSpan.FromMilliseconds(160)), new KeySpline(0.23, 1, 0.32, 1)));
        scale.BeginAnimation(ScaleTransform.ScaleXProperty, animation);
        scale.BeginAnimation(ScaleTransform.ScaleYProperty, animation);
    }
}
