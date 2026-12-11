using System.ComponentModel;
using System.Windows.Media.Animation;
using ParentalControl.Admin.ViewModels;
using ParentalControl.Shared;

namespace ParentalControl.Admin.Views;

public partial class WizardView : System.Windows.Controls.UserControl
{
    public WizardView()
    {
        InitializeComponent();
        DataContextChanged += (_, e) =>
        {
            if (e.OldValue is WizardViewModel old) old.PropertyChanged -= OnPageChanged;
            if (e.NewValue is WizardViewModel model) model.PropertyChanged += OnPageChanged;
        };
    }

    /// <summary>A new step (or child) starts at the top and fades in over 160 ms.</summary>
    private void OnPageChanged(object? sender, PropertyChangedEventArgs e)
    {
        if (e.PropertyName is not (nameof(WizardViewModel.StepIndex) or nameof(WizardViewModel.ChildIndex))) return;

        Scroller.ScrollToTop();
        if (Motion.Enabled)
            Page.BeginAnimation(OpacityProperty, new DoubleAnimation(0, 1, TimeSpan.FromMilliseconds(160)));
    }
}
