using System.Windows;
using System.Windows.Threading;
using ParentalControl.Shared;

namespace ParentalControl.Agent;

/// <summary>
/// Tells the holder that a sibling wants the PC. ASKING offers three answers; a forced countdown only informs.
/// Closing the window, or letting the time run out, sends nothing.
/// </summary>
public partial class TurnDialogWindow : Window
{
    private readonly Action<string> _onAnswer;
    private readonly DispatcherTimer _timer;
    private readonly DateTime _deadline;
    private readonly string _countdownKey;
    private bool _answered;

    public TurnDialogWindow(TurnDto turn, Action<string> onAnswer)
    {
        InitializeComponent();
        ThemeManager.Attach(this);
        _onAnswer = onAnswer;

        var forced = turn.forced;
        TitleText.Text = Title = L.T(forced ? "agent.turn.forced_title" : "agent.turn.title", turn.requester);
        AskingPanel.Visibility = forced ? Visibility.Collapsed : Visibility.Visible;
        OkButton.Visibility = forced ? Visibility.Visible : Visibility.Collapsed;

        _countdownKey = forced ? "agent.turn.forced_body" : "agent.turn.answer_in";
        // A deadline rather than a counter, so sleep does not stretch the time.
        _deadline = DateTime.UtcNow.AddSeconds(forced ? turn.lockSeconds : turn.answerSeconds);
        ShowTimeLeft();

        _timer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(1) };
        _timer.Tick += (_, _) =>
        {
            if (DateTime.UtcNow >= _deadline) Close();
            else ShowTimeLeft();
        };
        _timer.Start();
        Closed += (_, _) => _timer.Stop();
    }

    private void ShowTimeLeft()
    {
        var left = TimeSpan.FromSeconds(Math.Max(0, Math.Ceiling((_deadline - DateTime.UtcNow).TotalSeconds)));
        CountdownText.Text = L.T(_countdownKey, $"{(int)left.TotalMinutes:D2}:{left.Seconds:D2}");
    }

    private void Window_Loaded(object sender, RoutedEventArgs e)
    {
        PromptDialogWindow.CenterOnScreen(this, -1);
        Activate();
    }

    private void Answer_Click(object sender, RoutedEventArgs e)
    {
        if (_answered) return;
        _answered = true;
        var answer = (string)((FrameworkElement)sender).Tag;
        Close();
        _onAnswer(answer);
    }

    private void Ok_Click(object sender, RoutedEventArgs e) => Close();
}
