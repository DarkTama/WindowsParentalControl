using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;

namespace ParentalControl.Admin.ViewModels;

/// <summary>Stub of the first-run wizard: the shell's step list follows <see cref="StepIndex"/>.</summary>
public partial class WizardViewModel : ObservableObject
{
    private readonly Action _finished;

    [ObservableProperty]
    private int _stepIndex;

    public WizardViewModel(Action finished) => _finished = finished;

    [RelayCommand]
    private void Finish() => _finished();

    [RelayCommand]
    private void OpenWeb() => MainViewModel.OpenWeb();
}
