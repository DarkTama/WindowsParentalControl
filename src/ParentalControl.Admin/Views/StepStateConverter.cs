using System.Globalization;
using System.Windows.Data;

namespace ParentalControl.Admin.Views;

/// <summary>(current step index from 0, step number from 1) to "done", "current" or "todo".</summary>
public sealed class StepStateConverter : IMultiValueConverter
{
    public object Convert(object[] values, Type targetType, object parameter, CultureInfo culture)
    {
        if (values is not [int index, string number]) return "todo";
        var step = int.Parse(number, CultureInfo.InvariantCulture) - 1;
        return step < index ? "done" : step == index ? "current" : "todo";
    }

    public object[] ConvertBack(object value, Type[] targetTypes, object parameter, CultureInfo culture) =>
        throw new NotSupportedException();
}
