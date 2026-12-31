import './assets/elm-datepicker.css';
import 'bootstrap/dist/css/bootstrap.min.css';
import 'font-awesome/css/font-awesome.min.css';
import './assets/ng.css';
import './assets/silences.css';
import './graphs.js';
import { Elm } from './Main.elm';

// Rendering and navigation also work with blocked or corrupt local storage.
function preference(name, json = false) {
    try {
        const value = localStorage.getItem(name);
        return json ? JSON.parse(value) : value;
    } catch { return null; }
}

function persist(name, value) {
    try { localStorage.setItem(name, value); } catch {}
}

const app = Elm.Main.init({
    node: document.getElementById('root'),
    flags: {
        production: true,
        firstDayOfWeek: preference('firstDayOfWeek', true),
        defaultCreator: preference('defaultCreator'),
        groupExpandAll: preference('groupExpandAll', true)
    }
});

app.ports.persistDefaultCreator.subscribe(function(name) {
    persist('defaultCreator', name);
});

app.ports.persistGroupExpandAll.subscribe(function(expanded) {
    persist('groupExpandAll', JSON.stringify(expanded));
});

app.ports.persistFirstDayOfWeek.subscribe(function(firstDayOfWeek) {
    persist('firstDayOfWeek', JSON.stringify(firstDayOfWeek));
});

document.addEventListener('keydown', event => {
    if (event.isComposing || event.ctrlKey || event.metaKey || event.altKey) return;
    const search = document.querySelector('.ng-alerts #filter-bar-matcher');
    if (!search) return;
    if (event.key === '/' && !event.target.closest('input,select,textarea,button')) {
        event.preventDefault();
        search.focus();
    } else if (document.activeElement === search) {
        if (event.key === 'ArrowDown') document.querySelector('.ng-toggle')?.focus();
        if (event.key === 'Escape') {
            search.value = '';
            search.dispatchEvent(new Event('input'));
        }
    }
});
