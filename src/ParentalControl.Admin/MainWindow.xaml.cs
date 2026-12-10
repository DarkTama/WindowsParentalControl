using System.Windows;
using ParentalControl.Admin.ViewModels;
using ParentalControl.Shared;

namespace ParentalControl.Admin;

public partial class MainWindow : Window
{
    public MainWindow()
    {
        InitializeComponent();
        ThemeManager.Attach(this);
        Closed += (_, _) => (DataContext as MainViewModel)?.Stop();
    }
}
