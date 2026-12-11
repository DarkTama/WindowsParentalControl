using System.Windows;
using System.Windows.Markup;

namespace ParentalControl.UiSmoke;

/// <summary>A gallery of the Controls.xaml styles.</summary>
internal static class ControlCases
{
    public static IEnumerable<(string Name, Func<FrameworkElement> Build)> All()
    {
        yield return ("controls", () => (FrameworkElement)XamlReader.Parse(Gallery));
    }

    private const string Gallery = """
        <StackPanel xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation" Width="520">
          <Border Style="{DynamicResource Card}" Margin="16">
            <StackPanel>
              <TextBlock Style="{DynamicResource Text.Title}" Text="{DynamicResource admin.children.title}" />
              <TextBlock Style="{DynamicResource Text.Body}" Text="{DynamicResource admin.totp.intro}" Margin="0,8,0,0" />
              <TextBlock Style="{DynamicResource Text.Hint}" Text="{DynamicResource admin.children.hint}" Margin="0,8,0,0" />
              <TextBlock Style="{DynamicResource Text.Label}" Text="{DynamicResource admin.schedule.minutes}" Margin="0,12,0,4" />
              <TextBox Text="120" />
              <TextBox Text="17:00" IsEnabled="False" Margin="0,8,0,0" />
              <ComboBox SelectedIndex="0" Margin="0,8,0,0">
                <ComboBoxItem Content="{DynamicResource agent.settings.top_right}" />
              </ComboBox>
              <Border BorderThickness="1" BorderBrush="{DynamicResource --line}" CornerRadius="8" Padding="4" Margin="0,8,0,0">
                <StackPanel>
                  <ComboBoxItem Content="{DynamicResource agent.settings.theme_light}" IsSelected="True" />
                  <ComboBoxItem Content="{DynamicResource agent.settings.theme_dark}" />
                </StackPanel>
              </Border>
              <Slider Minimum="20" Maximum="100" Value="60" Margin="0,8,0,0" />
              <CheckBox Content="{DynamicResource admin.schedule.keep}" IsChecked="True" Margin="0,8,0,0" />
              <CheckBox Content="{DynamicResource admin.children.admin_note}" />
              <CheckBox Content="{DynamicResource admin.children.administrator}" IsEnabled="False" />
              <WrapPanel Margin="0,8,0,0">
                <RadioButton Style="{DynamicResource Chip}" IsChecked="True" Content="{DynamicResource admin.theme.system}" Margin="0,0,8,8" />
                <RadioButton Style="{DynamicResource Chip}" Content="{DynamicResource admin.theme.light}" Margin="0,0,8,8" />
                <ToggleButton Style="{DynamicResource Chip}" Content="{DynamicResource admin.theme.dark}" Margin="0,0,8,8" />
              </WrapPanel>
              <WrapPanel Margin="0,8,0,0">
                <Button Style="{DynamicResource Btn.Primary}" Content="{DynamicResource admin.next}" Margin="0,0,8,8" />
                <Button Style="{DynamicResource Btn.Secondary}" Content="{DynamicResource admin.back}" Margin="0,0,8,8" />
                <Button Style="{DynamicResource Btn.Danger}" Content="{DynamicResource admin.totp.disable}" Margin="0,0,8,8" />
                <Button Style="{DynamicResource Btn.Ghost}" Content="{DynamicResource admin.status.rerun}" Margin="0,0,8,8" />
                <Button Style="{DynamicResource Btn.Primary}" Content="{DynamicResource admin.finish}" IsEnabled="False" Margin="0,0,8,8" />
              </WrapPanel>
            </StackPanel>
          </Border>
        </StackPanel>
        """;
}
