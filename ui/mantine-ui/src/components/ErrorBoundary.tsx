// Modified by Alertmanager NG to keep failed requests in the shared layout.
import { Component, type ErrorInfo, type ReactNode } from 'react';

import { useLocation } from 'react-router-dom';

interface Props {
  children?: ReactNode;
  title?: string;
}

interface State {
  error: Error | null;
}

class ErrorBoundary extends Component<Props, State> {
  public state: State = {
    error: null,
  };

  public static getDerivedStateFromError(error: Error): State {
    // Update state so the next render will show the fallback UI.
    return { error };
  }

  public componentDidCatch(error: Error, errorInfo: ErrorInfo) {
    console.error('Uncaught error:', error, errorInfo);
  }

  public render() {
    if (this.state.error !== null) {
      return (
        <section className="status-panel status-error" role="alert">
          <h2>{this.props.title || 'Could not load this page'}</h2>
          <p>{this.state.error.message}</p>
          <button type="button" onClick={() => window.location.reload()}>
            Try again
          </button>
        </section>
      );
    }

    return this.props.children;
  }
}

const ResettingErrorBoundary = (props: Props) => {
  const location = useLocation();
  return (
    <ErrorBoundary key={location.pathname} title={props.title}>
      {props.children}
    </ErrorBoundary>
  );
};

export default ResettingErrorBoundary;
