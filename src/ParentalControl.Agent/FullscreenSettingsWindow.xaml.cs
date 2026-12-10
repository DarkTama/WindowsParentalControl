using System.Windows;
using System.Windows.Controls;
using ParentalControl.Shared;
using WinFormsScreen = System.Windows.Forms.Screen;

namespace ParentalControl.Agent;

public partial class FullscreenSettingsWindow : Window
{
    private readonly WidgetSettings _settings;
    private readonly Action<WidgetSettings>? _onSave;
    private readonly Action<WidgetSettings>? _onPreview;

    public FullscreenSettingsWindow(WidgetSettings settings, Action<WidgetSettings>? onSave = null, Action<WidgetSettings>? onPreview = null)
    {
        InitializeComponent();
        ThemeManager.Attach(this);
        _settings = settings;
        _onSave = onSave;
        _onPreview = onPreview;

        LoadScreens();
        ApplyToUI();
    }

    private void LoadScreens()
    {
        MonitorCombo.Items.Clear();
        var screens = WinFormsScreen.AllScreens;
        for (int i = 0; i < screens.Length; i++)
        {
            var text = L.T("agent.settings.monitor_item", i + 1, screens[i].Bounds.Width, screens[i].Bounds.Height);
            if (screens[i].Primary) text += " " + L.T("agent.settings.primary");
            var item = new ComboBoxItem { Content = text, Tag = i };
            MonitorCombo.Items.Add(item);
        }

        var targetIdx = Math.Min(_settings.TargetMonitorIndex, Math.Max(0, screens.Length - 1));
        if (MonitorCombo.Items.Count > targetIdx)
        {
            MonitorCombo.SelectedIndex = targetIdx;
        }
    }

    private void ApplyToUI()
    {
        // Corner
        foreach (ComboBoxItem item in CornerCombo.Items)
        {
            if (item.Tag?.ToString() == _settings.CornerDock.ToString())
            {
                CornerCombo.SelectedItem = item;
                break;
            }
        }

        // Opacity
        OpacitySlider.Value = (int)(_settings.FullscreenOpacity * 100);
        OpacityLabel.Text = $"{OpacitySlider.Value}%";

        // Auto collapse
        AutoCollapseCheck.IsChecked = _settings.AutoCollapseSingleScreen;

        // Theme: the current mode, changed only on Save
        foreach (ComboBoxItem item in ThemeCombo.Items)
        {
            if (item.Tag?.ToString() == ThemeManager.Mode)
            {
                ThemeCombo.SelectedItem = item;
                break;
            }
        }
    }

    private WidgetSettings ReadFromUI()
    {
        var settings = new WidgetSettings
        {
            CornerDock = CornerCombo.SelectedItem is ComboBoxItem cItem && Enum.TryParse<CornerPreset>(cItem.Tag?.ToString(), out var preset)
                ? preset
                : CornerPreset.TopRight,
            TargetMonitorIndex = MonitorCombo.SelectedItem is ComboBoxItem mItem && mItem.Tag is int idx ? idx : 0,
            FullscreenOpacity = OpacitySlider.Value / 100.0,
            AutoCollapseSingleScreen = AutoCollapseCheck.IsChecked ?? true,
            LastUserX = _settings.LastUserX,
            LastUserY = _settings.LastUserY
        };
        return settings;
    }

    private string SelectedTheme() =>
        ThemeCombo.SelectedItem is ComboBoxItem { Tag: string mode } ? mode : ThemeManager.Mode;

    private void OpacitySlider_ValueChanged(object sender, RoutedPropertyChangedEventArgs<double> e)
    {
        if (OpacityLabel != null)
        {
            OpacityLabel.Text = $"{(int)e.NewValue}%";
        }
    }

    private void PreviewBtn_Click(object sender, RoutedEventArgs e)
    {
        var tempSettings = ReadFromUI();
        _onPreview?.Invoke(tempSettings);
    }

    private void SaveBtn_Click(object sender, RoutedEventArgs e)
    {
        var newSettings = ReadFromUI();
        newSettings.Save();
        _onSave?.Invoke(newSettings);
        ThemeManager.SetMode(SelectedTheme());
        Close();
    }

    private void CancelBtn_Click(object sender, RoutedEventArgs e)
    {
        Close();
    }
}
